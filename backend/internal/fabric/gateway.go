package fabric

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/hyperledger/fabric-gateway/pkg/identity"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

// GatewayConfig configures the real client.
type GatewayConfig struct {
	CryptoDir string
	Channel   string
	Chaincode string
	// Peers maps MSP ID to the peer host:port reachable from the backend.
	Peers map[string]string
	// TLSNames maps MSP ID to the TLS server name override (peer hostname).
	TLSNames map[string]string
	// Domains maps MSP ID to the org domain (itb.local) of the crypto layout.
	Domains map[string]string
	// ReaderMSP is the org whose reader identity serves reads.
	ReaderMSP string

	EvaluateTimeout, EndorseTimeout, SubmitTimeout, CommitTimeout time.Duration
}

// Gateway is the Fabric Gateway implementation of Client. It has run against the native Fabric network (native-fabric/) and
// is vetted; see native-fabric/README.md.
type Gateway struct {
	cfg GatewayConfig

	mu    sync.Mutex
	conns map[string]*grpc.ClientConn
	gws   map[Identity]*client.Gateway
}

var _ Client = (*Gateway)(nil)

// NewGateway builds the client lazily: identities and connections are opened on
// first use, so the backend can start before the network is up.
func NewGateway(cfg GatewayConfig) *Gateway {
	if cfg.EvaluateTimeout == 0 {
		cfg.EvaluateTimeout = 10 * time.Second
	}
	if cfg.EndorseTimeout == 0 {
		cfg.EndorseTimeout = 30 * time.Second
	}
	if cfg.SubmitTimeout == 0 {
		cfg.SubmitTimeout = 30 * time.Second
	}
	if cfg.CommitTimeout == 0 {
		cfg.CommitTimeout = 90 * time.Second
	}
	return &Gateway{cfg: cfg, conns: map[string]*grpc.ClientConn{}, gws: map[Identity]*client.Gateway{}}
}

// UserName returns the enrolled user name for an identity, following
// contracts/identities.md (itb-registrar, regulator-governanceAdmin, ...).
func UserName(id Identity) string {
	return strings.ToLower(strings.TrimSuffix(id.MSP, "MSP")) + "-" + string(id.Role)
}

func (g *Gateway) userDir(id Identity) (string, error) {
	domain := g.cfg.Domains[id.MSP]
	if domain == "" {
		return "", fmt.Errorf("no domain configured for %s", id.MSP)
	}
	return filepath.Join(g.cfg.CryptoDir, "peerOrganizations", domain, "users", UserName(id)), nil
}

func firstFile(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			return os.ReadFile(filepath.Join(dir, e.Name()))
		}
	}
	return nil, fmt.Errorf("no files in %s", dir)
}

func (g *Gateway) connection(id Identity, userDir string) (*grpc.ClientConn, error) {
	endpoint, ok := g.cfg.Peers[id.MSP]
	if !ok {
		return nil, fmt.Errorf("no peer endpoint configured for %s", id.MSP)
	}
	domain := g.cfg.Domains[id.MSP]
	caPath := filepath.Join(g.cfg.CryptoDir, "peerOrganizations", domain, "peers", "peer0."+domain, "tls", "ca.crt")
	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("read peer TLS CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("peer TLS CA contains no certificate")
	}
	tlsCfg := &tls.Config{RootCAs: pool, ServerName: g.cfg.TLSNames[id.MSP], MinVersion: tls.VersionTLS12}
	// Optional client TLS certificate (mutual TLS) when the identity has one.
	crt, key := filepath.Join(userDir, "tls", "client.crt"), filepath.Join(userDir, "tls", "client.key")
	if _, e1 := os.Stat(crt); e1 == nil {
		if _, e2 := os.Stat(key); e2 == nil {
			pair, err := tls.LoadX509KeyPair(crt, key)
			if err != nil {
				return nil, fmt.Errorf("load client TLS pair: %w", err)
			}
			tlsCfg.Certificates = []tls.Certificate{pair}
		}
	}
	return grpc.NewClient(endpoint, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)))
}

// contract returns (and caches) a gateway contract for the identity.
func (g *Gateway) contract(id Identity) (*client.Contract, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if gw, ok := g.gws[id]; ok {
		return gw.GetNetwork(g.cfg.Channel).GetContract(g.cfg.Chaincode), nil
	}
	dir, err := g.userDir(id)
	if err != nil {
		return nil, err
	}
	certPEM, err := firstFile(filepath.Join(dir, "msp", "signcerts"))
	if err != nil {
		return nil, fmt.Errorf("read signing certificate for %s: %w", UserName(id), err)
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		return nil, err
	}
	x509id, err := identity.NewX509Identity(id.MSP, cert)
	if err != nil {
		return nil, err
	}
	keyPEM, err := firstFile(filepath.Join(dir, "msp", "keystore"))
	if err != nil {
		return nil, fmt.Errorf("read private key for %s: %w", UserName(id), err)
	}
	priv, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, err
	}
	sign, err := identity.NewPrivateKeySign(priv)
	if err != nil {
		return nil, err
	}
	conn, err := g.connection(id, dir)
	if err != nil {
		return nil, err
	}
	gw, err := client.Connect(x509id, client.WithSign(sign), client.WithClientConnection(conn),
		client.WithEvaluateTimeout(g.cfg.EvaluateTimeout), client.WithEndorseTimeout(g.cfg.EndorseTimeout),
		client.WithSubmitTimeout(g.cfg.SubmitTimeout), client.WithCommitStatusTimeout(g.cfg.CommitTimeout))
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	g.conns[UserName(id)] = conn
	g.gws[id] = gw
	return gw.GetNetwork(g.cfg.Channel).GetContract(g.cfg.Chaincode), nil
}

func (g *Gateway) reader() Identity { return Identity{Role: RoleReader, MSP: g.cfg.ReaderMSP} }
func (g *Gateway) governance() Identity {
	return Identity{Role: RoleGovernanceAdmin, MSP: RegulatorMSP}
}

// CommitFailedError means the transaction was ordered but invalidated at
// commit (for example MVCC_READ_CONFLICT). It did not change the ledger.
type CommitFailedError struct{ Detail string }

func (e *CommitFailedError) Error() string { return "transaction invalid at commit: " + e.Detail }

// MapError converts a gateway error into *Error (chaincode rejection),
// *CommitFailedError, or *UnavailableError. Exported for tests.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*Error); ok {
		return err
	}
	var commit *client.CommitError
	if errors.As(err, &commit) {
		return &CommitFailedError{Detail: commit.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &UnavailableError{Err: err}
	}
	code := status.Code(err)
	var endorse *client.EndorseError
	if errors.As(err, &endorse) || code == codes.Unknown || code == codes.Aborted || code == codes.FailedPrecondition || code == codes.InvalidArgument {
		if ce := ParseChaincodeError(err.Error()); ce != nil {
			return ce
		}
	}
	return &UnavailableError{Err: err}
}

func (g *Gateway) evaluate(ctx context.Context, name string, args ...string) ([]byte, error) {
	c, err := g.contract(g.reader())
	if err != nil {
		return nil, &UnavailableError{Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, g.cfg.EvaluateTimeout+5*time.Second)
	defer cancel()
	out, err := c.EvaluateWithContext(ctx, name, client.WithArguments(args...))
	return out, MapError(err)
}

func (g *Gateway) submit(ctx context.Context, id Identity, name string, transient map[string][]byte, args ...string) ([]byte, TxResult, error) {
	c, err := g.contract(id)
	if err != nil {
		return nil, TxResult{}, &UnavailableError{Err: err}
	}
	opts := []client.ProposalOption{client.WithArguments(args...)}
	if transient != nil {
		opts = append(opts, client.WithTransient(transient))
	}
	// Submit waits for the commit status; only a VALID commit returns nil.
	ctx, cancel := context.WithTimeout(ctx, g.cfg.EndorseTimeout+g.cfg.SubmitTimeout+g.cfg.CommitTimeout)
	defer cancel()
	prop, err := c.NewProposal(name, opts...)
	if err != nil {
		return nil, TxResult{}, &UnavailableError{Err: err}
	}
	txn, err := prop.EndorseWithContext(ctx)
	if err != nil {
		return nil, TxResult{}, MapError(err)
	}
	commit, err := txn.SubmitWithContext(ctx)
	if err != nil {
		return nil, TxResult{TxID: txn.TransactionID()}, MapError(err)
	}
	st, err := commit.StatusWithContext(ctx)
	if err != nil {
		return nil, TxResult{TxID: txn.TransactionID()}, MapError(err)
	}
	if !st.Successful {
		return nil, TxResult{TxID: txn.TransactionID()}, &CommitFailedError{Detail: fmt.Sprintf("validation code %d (%s)", int32(st.Code), st.Code)}
	}
	return txn.Result(), TxResult{TxID: txn.TransactionID()}, nil
}

func decode[T any](b []byte, err error) (T, error) {
	var out T
	if err != nil {
		return out, err
	}
	if len(b) == 0 {
		return out, nil
	}
	if e := json.Unmarshal(b, &out); e != nil {
		return out, fmt.Errorf("decode chaincode response: %w", e)
	}
	return out, nil
}

func attTransient(att []byte) map[string][]byte { return map[string][]byte{"attestation": att} }

func (g *Gateway) SubmitIssue(ctx context.Context, id Identity, diplomaID, hash string, att []byte) (TxResult, error) {
	_, tx, err := g.submit(ctx, id, "IssueDiploma", attTransient(att), diplomaID, hash)
	return tx, err
}

func (g *Gateway) SubmitRevoke(ctx context.Context, id Identity, diplomaID, reason string) (TxResult, error) {
	_, tx, err := g.submit(ctx, id, "RevokeDiploma", nil, diplomaID, reason)
	return tx, err
}

func (g *Gateway) SubmitReplace(ctx context.Context, id Identity, oldID, newID, newHash, reason string, att []byte) (TxResult, error) {
	_, tx, err := g.submit(ctx, id, "ReplaceDiploma", attTransient(att), oldID, newID, newHash, reason)
	return tx, err
}

func (g *Gateway) VerifyDiploma(ctx context.Context, msp, diplomaID, hash string) (Registry, error) {
	return decode[Registry](g.evaluate(ctx, "VerifyDiploma", msp, diplomaID, hash))
}

func (g *Gateway) ReadDiploma(ctx context.Context, msp, diplomaID string) (Diploma, error) {
	return decode[Diploma](g.evaluate(ctx, "ReadDiploma", msp, diplomaID))
}

func (g *Gateway) GetHistory(ctx context.Context, msp, diplomaID string) ([]HistoryEntry, error) {
	return decode[[]HistoryEntry](g.evaluate(ctx, "GetDiplomaHistory", msp, diplomaID))
}

func (g *Gateway) ReadOracleKeys(ctx context.Context, msp string) ([]OracleKey, error) {
	return decode[[]OracleKey](g.evaluate(ctx, "ReadOracleKeys", msp))
}

func (g *Gateway) ReadIssuer(ctx context.Context, msp string) (Issuer, error) {
	return decode[Issuer](g.evaluate(ctx, "ReadIssuer", msp))
}

func (g *Gateway) ReadAuditAnchors(ctx context.Context) ([]Anchor, error) {
	return decode[[]Anchor](g.evaluate(ctx, "ReadAuditAnchors"))
}

func (g *Gateway) RegisterIssuer(ctx context.Context, msp string) (Issuer, error) {
	out, _, err := g.submit(ctx, g.governance(), "RegisterIssuer", nil, msp)
	return decode[Issuer](out, err)
}

func (g *Gateway) SetIssuerEnabled(ctx context.Context, msp string, enabled bool) (Issuer, error) {
	out, _, err := g.submit(ctx, g.governance(), "SetIssuerEnabled", nil, msp, fmt.Sprint(enabled))
	return decode[Issuer](out, err)
}

func (g *Gateway) RegisterOracleKey(ctx context.Context, msp, keyID, pubB64 string) error {
	_, _, err := g.submit(ctx, g.governance(), "RegisterOracleKey", nil, msp, keyID, pubB64)
	return err
}

func (g *Gateway) RevokeOracleKey(ctx context.Context, msp, keyID string) error {
	_, _, err := g.submit(ctx, g.governance(), "RevokeOracleKey", nil, msp, keyID)
	return err
}

func (g *Gateway) AnchorAuditLog(ctx context.Context, headHash string, count int64) (TxResult, error) {
	_, tx, err := g.submit(ctx, g.governance(), "AnchorAuditLog", nil, headHash, fmt.Sprint(count))
	return tx, err
}

func (g *Gateway) PurgeHolder(ctx context.Context, id Identity, diplomaID string) (TxResult, error) {
	_, tx, err := g.submit(ctx, id, "PurgeHolder", nil, diplomaID)
	return tx, err
}

func (g *Gateway) Network() string {
	return fmt.Sprintf("channel %s, chaincode %s, reader peer %s", g.cfg.Channel, g.cfg.Chaincode, g.cfg.Peers[g.cfg.ReaderMSP])
}

// Close releases all gateways and connections.
func (g *Gateway) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var first error
	for k, gw := range g.gws {
		if err := gw.Close(); err != nil && first == nil {
			first = err
		}
		delete(g.gws, k)
	}
	for k, c := range g.conns {
		_ = c.Close()
		delete(g.conns, k)
	}
	return first
}
