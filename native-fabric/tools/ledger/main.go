// Command ledger reads and decodes the REAL Fabric ledger of the native
// network over a peer's Deliver service, with no Docker and no jq. It is the
// engine behind native-fabric/inspect.sh.
//
//	ledger blocks  -last N | -from A -to B   compact table of blocks and transactions
//	ledger follow  [-replay N]               print every new block as it commits (Ctrl-C to stop)
//	ledger tx      -id TXID                  one transaction in detail (read/write set, event, endorsers)
//	ledger events  [-last N]                 chaincode events of the last N blocks
//	ledger scan    -terms FILE | -term T...  privacy check: search every raw block for the given strings
//	ledger pretty                            indent JSON read from stdin (no jq needed)
//	ledger height                            current height and block hashes
//
// Common flags: -peer, -tls-ca, -cert, -key, -mspid, -channel (inspect.sh fills them in).
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/identity"
	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset/kvrwset"
	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type conn struct {
	peerAddr, tlsCA, certFile, keyFile, mspID, channel, serverName string
	color                                                          bool
}

func (c *conn) flags(fs *flag.FlagSet) {
	fs.StringVar(&c.peerAddr, "peer", "localhost:7051", "peer address")
	fs.StringVar(&c.serverName, "server-name", "", "TLS server name override")
	fs.StringVar(&c.tlsCA, "tls-ca", "", "peer TLS CA certificate (PEM)")
	fs.StringVar(&c.certFile, "cert", "", "reader identity certificate (PEM)")
	fs.StringVar(&c.keyFile, "key", "", "reader identity private key (PEM)")
	fs.StringVar(&c.mspID, "mspid", "ITBMSP", "MSP ID of the reader identity")
	fs.StringVar(&c.channel, "channel", "diplomas", "channel")
	fs.BoolVar(&c.color, "color", false, "ANSI colour")
}

func main() {
	if len(os.Args) < 2 {
		fail("usage: ledger blocks|follow|tx|events|scan|height [flags]")
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "blocks":
		cmdBlocks(args)
	case "follow":
		cmdFollow(args)
	case "tx":
		cmdTx(args)
	case "events":
		cmdEvents(args)
	case "scan":
		cmdScan(args)
	case "height":
		cmdHeight(args)
	case "pretty":
		cmdPretty()
	default:
		fail("unknown command %q", cmd)
	}
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "ledger: "+f+"\n", a...)
	os.Exit(1)
}

// ---------------------------------------------------------------- deliver ---

type client struct {
	c    *conn
	cc   *grpc.ClientConn
	id   *identity.X509Identity
	sign identity.Sign
}

func (c *conn) dial() *client {
	ca, err := os.ReadFile(c.tlsCA)
	if err != nil {
		fail("read -tls-ca: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		fail("-tls-ca holds no certificate")
	}
	name := c.serverName
	if name == "" {
		name = strings.Split(c.peerAddr, ":")[0]
	}
	cc, err := grpc.NewClient(c.peerAddr, grpc.WithTransportCredentials(
		credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12})))
	if err != nil {
		fail("dial %s: %v", c.peerAddr, err)
	}
	certPEM, err := os.ReadFile(c.certFile)
	if err != nil {
		fail("read -cert: %v", err)
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		fail("certificate: %v", err)
	}
	keyPEM, err := os.ReadFile(c.keyFile)
	if err != nil {
		fail("read -key: %v", err)
	}
	key, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		fail("private key: %v", err)
	}
	id, err := identity.NewX509Identity(c.mspID, cert)
	if err != nil {
		fail("identity: %v", err)
	}
	sign, err := identity.NewPrivateKeySign(key)
	if err != nil {
		fail("signer: %v", err)
	}
	return &client{c: c, cc: cc, id: id, sign: sign}
}

func seekPos(n int64) *orderer.SeekPosition { // n < 0: newest
	if n < 0 {
		return &orderer.SeekPosition{Type: &orderer.SeekPosition_Newest{Newest: &orderer.SeekNewest{}}}
	}
	return &orderer.SeekPosition{Type: &orderer.SeekPosition_Specified{Specified: &orderer.SeekSpecified{Number: uint64(n)}}}
}

// stream sends one signed seek request and calls fn for each block until the
// stream ends (or fn returns false). stop < 0 means "newest"; stop == maxStop
// waits forever for new blocks.
const maxStop = int64(math.MaxInt64)

func (cl *client) stream(ctx context.Context, start, stop int64, fn func(*common.Block) bool) error {
	stopPos := seekPos(stop)
	if stop == maxStop {
		stopPos = &orderer.SeekPosition{Type: &orderer.SeekPosition_Specified{Specified: &orderer.SeekSpecified{Number: math.MaxUint64}}}
	}
	seek, _ := proto.Marshal(&orderer.SeekInfo{Start: seekPos(start), Stop: stopPos, Behavior: orderer.SeekInfo_BLOCK_UNTIL_READY})
	nonce := make([]byte, 24)
	sum := sha256.Sum256(seek)
	copy(nonce, sum[:])
	idBytes, _ := proto.Marshal(&msp.SerializedIdentity{Mspid: cl.id.MspID(), IdBytes: cl.id.Credentials()})
	chdr, _ := proto.Marshal(&common.ChannelHeader{
		Type: int32(common.HeaderType_DELIVER_SEEK_INFO), ChannelId: cl.c.channel, Timestamp: timestamppb.Now(),
	})
	shdr, _ := proto.Marshal(&common.SignatureHeader{Creator: idBytes, Nonce: nonce})
	payload, _ := proto.Marshal(&common.Payload{Header: &common.Header{ChannelHeader: chdr, SignatureHeader: shdr}, Data: seek})
	digest := sha256.Sum256(payload)
	sig, err := cl.sign(digest[:])
	if err != nil {
		return err
	}
	stream, err := peer.NewDeliverClient(cl.cc).Deliver(ctx)
	if err != nil {
		return err
	}
	if err := stream.Send(&common.Envelope{Payload: payload, Signature: sig}); err != nil {
		return err
	}
	for {
		resp, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		switch t := resp.Type.(type) {
		case *peer.DeliverResponse_Block:
			if !fn(t.Block) {
				return nil
			}
		case *peer.DeliverResponse_Status:
			if t.Status != common.Status_SUCCESS {
				return fmt.Errorf("deliver status %s", t.Status)
			}
			return nil
		}
	}
}

func (cl *client) height(ctx context.Context) (uint64, *common.Block) {
	var last *common.Block
	if err := cl.stream(ctx, -1, -1, func(b *common.Block) bool { last = b; return true }); err != nil || last == nil {
		fail("cannot read the newest block: %v", err)
	}
	return last.Header.Number + 1, last
}

// ----------------------------------------------------------------- decode ---

type endorser struct{ MSP, Name string }

type kvw struct {
	Key      string `json:"key"`
	Value    string `json:"value,omitempty"`
	IsDelete bool   `json:"isDelete,omitempty"`
}

type nsRW struct {
	Namespace string   `json:"namespace"`
	Reads     []string `json:"reads"`
	Writes    []kvw    `json:"writes"`
	// Hashed (private data) writes as they appear in the block: hashes only.
	Collections []collRW `json:"collections,omitempty"`
}

type collRW struct {
	Name           string   `json:"collection"`
	HashedWrites   int      `json:"hashedWrites"`
	KeyHashSamples []string `json:"keyHashSamples,omitempty"`
	PvtRwsetHash   string   `json:"pvtRwsetHash,omitempty"`
}

type txInfo struct {
	Block      uint64     `json:"block"`
	Index      int        `json:"index"`
	TxID       string     `json:"txId"`
	Type       string     `json:"type"`
	Time       time.Time  `json:"timestamp"`
	CreatorMSP string     `json:"creatorMsp"`
	Creator    string     `json:"creator"`
	Role       string     `json:"role,omitempty"`
	Chaincode  string     `json:"chaincode,omitempty"`
	Function   string     `json:"function,omitempty"`
	Args       []string   `json:"args,omitempty"`
	Endorsers  []endorser `json:"endorsers,omitempty"`
	Code       string     `json:"validationCode"`
	Response   string     `json:"response,omitempty"`
	Event      string     `json:"event,omitempty"`
	EventData  string     `json:"eventPayload,omitempty"`
	RW         []nsRW     `json:"rwset,omitempty"`
	TransientN int        `json:"-"`
}

type blockInfo struct {
	Number   uint64
	Hash     string
	Prev     string
	DataHash string
	Txs      []txInfo
	Raw      []byte
}

var argNames = map[string][]string{
	"RegisterIssuer":                     {"mspId"},
	"SetIssuerEnabled":                   {"mspId", "enabled"},
	"RegisterOracleKey":                  {"issuerMSP", "keyId", "publicKey"},
	"RevokeOracleKey":                    {"issuerMSP", "keyId"},
	"IssueDiploma":                       {"diplomaId", "documentHash"},
	"RevokeDiploma":                      {"diplomaId", "reasonCode"},
	"ReplaceDiploma":                     {"oldId", "newId", "newHash", "reasonCode"},
	"AnchorAuditLog":                     {"headHash", "count"},
	"PurgeHolder":                        {"diplomaId"},
	"ReadDiploma":                        {"issuerMSP", "diplomaId"},
	"VerifyDiploma":                      {"issuerMSP", "diplomaId", "candidateHash"},
	"GetDiplomaHistory":                  {"issuerMSP", "diplomaId"},
	"ReadOracleKeys":                     {"issuerMSP"},
	"ReadIssuer":                         {"mspId"},
	"ReadAuditAnchors":                   {},
	"ApproveChaincodeDefinitionForMyOrg": nil,
}

// short keeps IDs readable and cuts only long hex digests (hashes, tx ids, keys).
func short(s string) string {
	if len(s) >= 44 {
		return s[:12] + "..."
	}
	return s
}

func hex8(b []byte) string {
	h := hex.EncodeToString(b)
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func printable(b []byte) string {
	for _, c := range b {
		if c < 0x20 && c != 0 || c == 0x7f {
			return "(binary " + fmt.Sprint(len(b)) + " bytes)"
		}
	}
	return strings.ReplaceAll(string(b), "\x00", "|")
}

func parseIdentity(raw []byte) (mspID, cn, role string) {
	var si msp.SerializedIdentity
	if proto.Unmarshal(raw, &si) != nil {
		return "?", "?", ""
	}
	mspID = si.Mspid
	blk, _ := pem.Decode(si.IdBytes)
	if blk == nil {
		return mspID, "?", ""
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return mspID, "?", ""
	}
	cn = cert.Subject.CommonName
	for _, e := range cert.Extensions {
		if e.Id.String() == "1.2.3.4.5.6.7.8.1" { // Fabric CA attribute extension
			var a struct {
				Attrs map[string]string `json:"attrs"`
			}
			if json.Unmarshal(e.Value, &a) == nil {
				role = a.Attrs["role"]
			}
		}
	}
	return
}

func headerHash(h *common.BlockHeader) []byte {
	type hdr struct {
		Number       int64
		PreviousHash []byte
		DataHash     []byte
	}
	der, _ := asn1.Marshal(hdr{int64(h.Number), h.PreviousHash, h.DataHash})
	s := sha256.Sum256(der)
	return s[:]
}

func decodeBlock(b *common.Block) blockInfo {
	raw, _ := proto.Marshal(b)
	bi := blockInfo{Number: b.Header.Number, Hash: hex.EncodeToString(headerHash(b.Header)),
		Prev: hex.EncodeToString(b.Header.PreviousHash), DataHash: hex.EncodeToString(b.Header.DataHash), Raw: raw}
	var flags []byte
	if len(b.Metadata.Metadata) > int(common.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		flags = b.Metadata.Metadata[common.BlockMetadataIndex_TRANSACTIONS_FILTER]
	}
	for i, d := range b.Data.Data {
		t := decodeTx(b.Header.Number, i, d)
		if i < len(flags) {
			t.Code = peer.TxValidationCode(flags[i]).String()
		}
		bi.Txs = append(bi.Txs, t)
	}
	return bi
}

func decodeTx(num uint64, idx int, envBytes []byte) txInfo {
	t := txInfo{Block: num, Index: idx, Type: "UNKNOWN", Code: "?"}
	var env common.Envelope
	var pl common.Payload
	var ch common.ChannelHeader
	var sh common.SignatureHeader
	if proto.Unmarshal(envBytes, &env) != nil || proto.Unmarshal(env.Payload, &pl) != nil || pl.Header == nil ||
		proto.Unmarshal(pl.Header.ChannelHeader, &ch) != nil || proto.Unmarshal(pl.Header.SignatureHeader, &sh) != nil {
		return t
	}
	t.TxID = ch.TxId
	t.Type = common.HeaderType(ch.Type).String()
	if ch.Timestamp != nil {
		t.Time = ch.Timestamp.AsTime()
	}
	t.CreatorMSP, t.Creator, t.Role = parseIdentity(sh.Creator)
	if ch.Type != int32(common.HeaderType_ENDORSER_TRANSACTION) {
		return t
	}
	var tx peer.Transaction
	if proto.Unmarshal(pl.Data, &tx) != nil || len(tx.Actions) == 0 {
		return t
	}
	var cap peer.ChaincodeActionPayload
	if proto.Unmarshal(tx.Actions[0].Payload, &cap) != nil {
		return t
	}
	var cpp peer.ChaincodeProposalPayload
	if proto.Unmarshal(cap.ChaincodeProposalPayload, &cpp) == nil {
		var spec peer.ChaincodeInvocationSpec
		if proto.Unmarshal(cpp.Input, &spec) == nil && spec.ChaincodeSpec != nil {
			if spec.ChaincodeSpec.ChaincodeId != nil {
				t.Chaincode = spec.ChaincodeSpec.ChaincodeId.Name
			}
			if in := spec.ChaincodeSpec.Input; in != nil && len(in.Args) > 0 {
				t.Function = string(in.Args[0])
				for _, a := range in.Args[1:] {
					t.Args = append(t.Args, printable(a))
				}
				if t.Chaincode == "_lifecycle" { // protobuf arguments, not meaningful as text
					t.Args = nil
				}
			}
		}
	}
	if cap.Action == nil {
		return t
	}
	for _, e := range cap.Action.Endorsements {
		m, n, _ := parseIdentity(e.Endorser)
		t.Endorsers = append(t.Endorsers, endorser{m, n})
	}
	var prp peer.ProposalResponsePayload
	var ca peer.ChaincodeAction
	if proto.Unmarshal(cap.Action.ProposalResponsePayload, &prp) != nil || proto.Unmarshal(prp.Extension, &ca) != nil {
		return t
	}
	if ca.Response != nil {
		t.Response = fmt.Sprintf("%d %s", ca.Response.Status, ca.Response.Message)
	}
	if len(ca.Events) > 0 {
		var ev peer.ChaincodeEvent
		if proto.Unmarshal(ca.Events, &ev) == nil {
			t.Event, t.EventData = ev.EventName, string(ev.Payload)
		}
	}
	var txrw rwset.TxReadWriteSet
	if proto.Unmarshal(ca.Results, &txrw) == nil {
		for _, ns := range txrw.NsRwset {
			n := nsRW{Namespace: ns.Namespace}
			var kv kvrwset.KVRWSet
			if proto.Unmarshal(ns.Rwset, &kv) == nil {
				for _, r := range kv.Reads {
					n.Reads = append(n.Reads, printable([]byte(r.Key)))
				}
				for _, w := range kv.Writes {
					n.Writes = append(n.Writes, kvw{Key: printable([]byte(w.Key)), Value: clip(printable(w.Value), 160), IsDelete: w.IsDelete})
				}
			}
			for _, c := range ns.CollectionHashedRwset {
				cr := collRW{Name: c.CollectionName, PvtRwsetHash: hex.EncodeToString(c.PvtRwsetHash)}
				var h kvrwset.HashedRWSet
				if proto.Unmarshal(c.HashedRwset, &h) == nil {
					cr.HashedWrites = len(h.HashedWrites)
					for i, w := range h.HashedWrites {
						if i < 2 {
							cr.KeyHashSamples = append(cr.KeyHashSamples, hex8(w.KeyHash)+"...")
						}
					}
				}
				n.Collections = append(n.Collections, cr)
			}
			t.RW = append(t.RW, n)
		}
	}
	return t
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// ----------------------------------------------------------------- output ---

type palette struct{ on bool }

func (p palette) c(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p palette) code(v string) string {
	if v == "VALID" {
		return p.c("32;1", v)
	}
	return p.c("31;1", v)
}

func caller(t txInfo) string {
	s := t.CreatorMSP + "/" + t.Creator
	if t.Role != "" {
		s += " (role=" + t.Role + ")"
	}
	return s
}

func endorsers(t txInfo) string {
	var m []string
	for _, e := range t.Endorsers {
		m = append(m, e.MSP)
	}
	return strings.Join(m, " + ")
}

func call(t txInfo) string {
	names := argNames[t.Function]
	var parts []string
	for i, a := range t.Args {
		n := fmt.Sprintf("arg%d", i+1)
		if i < len(names) {
			n = names[i]
		}
		parts = append(parts, n+"="+short(a))
	}
	return fmt.Sprintf("%s.%s(%s)", t.Chaincode, t.Function, strings.Join(parts, ", "))
}

func printBlock(w io.Writer, bi blockInfo, p palette, compact bool) {
	fmt.Fprintf(w, "%s  hash=%s prev=%s data=%s  txs=%d\n", p.c("1", fmt.Sprintf("BLOCK #%d", bi.Number)),
		hex8(unhex(bi.Hash)), hex8(unhex(bi.Prev)), hex8(unhex(bi.DataHash)), len(bi.Txs))
	for _, t := range bi.Txs {
		ts := t.Time.UTC().Format("15:04:05")
		switch {
		case t.Chaincode == "" && t.Type == "CONFIG":
			fmt.Fprintf(w, "  %s  %s  CONFIG block (channel configuration)  by %s\n", p.code(t.Code), ts, caller(t))
		case t.Chaincode == "":
			fmt.Fprintf(w, "  %s  %s  %s tx %s\n", p.code(t.Code), ts, t.Type, short(t.TxID))
		default:
			fmt.Fprintf(w, "  %s  %s  tx %s  by %s\n", p.code(t.Code), ts, short(t.TxID), caller(t))
			fmt.Fprintf(w, "         %s\n", call(t))
			extra := "endorsed by " + endorsers(t)
			if t.Event != "" {
				extra += "   event " + t.Event
			}
			fmt.Fprintf(w, "         %s\n", extra)
			if !compact {
				printRW(w, t)
			}
		}
	}
}

func printRW(w io.Writer, t txInfo) {
	for _, ns := range t.RW {
		if ns.Namespace == "_lifecycle" || ns.Namespace == "lscc" {
			continue
		}
		fmt.Fprintf(w, "         namespace %s: %d reads, %d public writes\n", ns.Namespace, len(ns.Reads), len(ns.Writes))
		for _, x := range ns.Writes {
			op := "put"
			if x.IsDelete {
				op = "delete"
			}
			fmt.Fprintf(w, "           %s %s = %s\n", op, x.Key, x.Value)
		}
		for _, c := range ns.Collections {
			fmt.Fprintf(w, "           private collection %s: %d hashed write(s) only, key hashes %v (the data itself is not in this block)\n",
				c.Name, c.HashedWrites, c.KeyHashSamples)
		}
	}
}

func unhex(s string) []byte { b, _ := hex.DecodeString(s); return b }

// ----------------------------------------------------------------- commands -

func ctxSig() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func fetchRange(cl *client, ctx context.Context, from, to int64) []blockInfo {
	var out []blockInfo
	if err := cl.stream(ctx, from, to, func(b *common.Block) bool { out = append(out, decodeBlock(b)); return true }); err != nil {
		fail("deliver: %v", err)
	}
	return out
}

func cmdBlocks(args []string) {
	var c conn
	fs := flag.NewFlagSet("blocks", flag.ExitOnError)
	c.flags(fs)
	last := fs.Int("last", 5, "show the last N blocks")
	from := fs.Int64("from", -1, "first block")
	to := fs.Int64("to", -1, "last block (default newest)")
	compact := fs.Bool("compact", false, "omit the read/write set")
	asJSON := fs.Bool("json", false, "JSON output (full transaction ids, one object per block)")
	_ = fs.Parse(args)
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	h, _ := cl.height(ctx)
	start, stop := int64(h)-int64(*last), int64(h)-1
	if start < 0 {
		start = 0
	}
	if *from >= 0 {
		start = *from
	}
	if *to >= 0 {
		stop = *to
	}
	p := palette{c.color}
	if *asJSON {
		type jb struct {
			Number   uint64   `json:"number"`
			Hash     string   `json:"hash"`
			Prev     string   `json:"previousHash"`
			DataHash string   `json:"dataHash"`
			Txs      []txInfo `json:"transactions"`
		}
		var out []jb
		for _, bi := range fetchRange(cl, ctx, start, stop) {
			out = append(out, jb{bi.Number, bi.Hash, bi.Prev, bi.DataHash, bi.Txs})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}
	fmt.Printf("channel %s, height %d (showing blocks %d..%d)\n", c.channel, h, start, stop)
	for _, bi := range fetchRange(cl, ctx, start, stop) {
		printBlock(os.Stdout, bi, p, *compact)
	}
}

func cmdHeight(args []string) {
	var c conn
	fs := flag.NewFlagSet("height", flag.ExitOnError)
	c.flags(fs)
	_ = fs.Parse(args)
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	h, b := cl.height(ctx)
	fmt.Printf("height=%d currentBlockHash=%s previousBlockHash=%s\n", h, hex.EncodeToString(headerHash(b.Header)), hex.EncodeToString(b.Header.PreviousHash))
}

func cmdFollow(args []string) {
	var c conn
	fs := flag.NewFlagSet("follow", flag.ExitOnError)
	c.flags(fs)
	replay := fs.Int("replay", 0, "also show the last N existing blocks first")
	_ = fs.Parse(args)
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	h, _ := cl.height(ctx)
	start := int64(h) - int64(*replay)
	if start < 0 {
		start = 0
	}
	p := palette{c.color}
	fmt.Printf("%s channel %s on %s, height %d. Waiting for new blocks (Ctrl-C to stop)...\n", p.c("1", "LEDGER FOLLOW"), c.channel, c.peerAddr, h)
	err := cl.stream(ctx, start, maxStop, func(b *common.Block) bool {
		printBlock(os.Stdout, decodeBlock(b), p, true)
		return true
	})
	if err != nil {
		fail("deliver: %v", err)
	}
}

func allBlocks(cl *client, ctx context.Context) []blockInfo {
	h, _ := cl.height(ctx)
	return fetchRange(cl, ctx, 0, int64(h)-1)
}

func cmdTx(args []string) {
	var c conn
	fs := flag.NewFlagSet("tx", flag.ExitOnError)
	c.flags(fs)
	id := fs.String("id", "", "transaction id")
	asJSON := fs.Bool("json", false, "JSON output")
	_ = fs.Parse(args)
	if *id == "" {
		fail("tx: -id is required")
	}
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	for _, bi := range allBlocks(cl, ctx) {
		for _, t := range bi.Txs {
			if t.TxID != *id {
				continue
			}
			if *asJSON {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				_ = enc.Encode(t)
				return
			}
			p := palette{c.color}
			fmt.Printf("transaction %s\n", t.TxID)
			fmt.Printf("  block          #%d (index %d), block hash %s\n", bi.Number, t.Index, bi.Hash)
			fmt.Printf("  validation     %s\n", p.code(t.Code))
			fmt.Printf("  time           %s\n", t.Time.UTC().Format(time.RFC3339Nano))
			fmt.Printf("  type           %s\n", t.Type)
			fmt.Printf("  caller         %s\n", caller(t))
			if t.Chaincode != "" {
				fmt.Printf("  invocation     %s\n", call(t))
				fmt.Printf("  endorsed by    %s\n", endorsers(t))
				fmt.Printf("  response       %s\n", clip(t.Response, 200))
				if t.Event != "" {
					fmt.Printf("  event          %s %s\n", t.Event, t.EventData)
				}
				fmt.Println("  read/write set")
				for _, ns := range t.RW {
					if ns.Namespace == "_lifecycle" {
						continue // the chaincode-definition lookups every endorsement makes
					}
					fmt.Printf("    namespace %s\n", ns.Namespace)
					for _, r := range ns.Reads {
						fmt.Printf("      read   %s\n", r)
					}
					for _, w := range ns.Writes {
						op := "write "
						if w.IsDelete {
							op = "delete"
						}
						fmt.Printf("      %s %s = %s\n", op, w.Key, w.Value)
					}
					for _, cr := range ns.Collections {
						fmt.Printf("      private collection %s: %d hashed write(s), key hashes %v, pvt rwset hash %s...\n",
							cr.Name, cr.HashedWrites, cr.KeyHashSamples, clip(cr.PvtRwsetHash, 16))
					}
				}
			}
			return
		}
	}
	fail("transaction %s not found in channel %s", *id, c.channel)
}

func cmdEvents(args []string) {
	var c conn
	fs := flag.NewFlagSet("events", flag.ExitOnError)
	c.flags(fs)
	last := fs.Int("last", 50, "scan the last N blocks")
	_ = fs.Parse(args)
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	h, _ := cl.height(ctx)
	start := int64(h) - int64(*last)
	if start < 0 {
		start = 0
	}
	n := 0
	for _, bi := range fetchRange(cl, ctx, start, int64(h)-1) {
		for _, t := range bi.Txs {
			if t.Event == "" {
				continue
			}
			n++
			fmt.Printf("block #%-3d %s  %s  %-14s %s  (tx %s, %s)\n", bi.Number, t.Time.UTC().Format("15:04:05"), t.Code, t.Event, t.EventData, short(t.TxID), t.Function)
		}
	}
	if n == 0 {
		fmt.Println("no chaincode events in the scanned blocks")
	}
}

func cmdScan(args []string) {
	var c conn
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	c.flags(fs)
	termsFile := fs.String("terms", "", "file with one sensitive string per line")
	var terms multi
	fs.Var(&terms, "term", "sensitive string (repeatable)")
	_ = fs.Parse(args)
	if *termsFile != "" {
		b, err := os.ReadFile(*termsFile)
		if err != nil {
			fail("terms: %v", err)
		}
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				terms = append(terms, l)
			}
		}
	}
	if len(terms) == 0 {
		fail("scan: give -terms FILE or -term T")
	}
	ctx, cancel := ctxSig()
	defer cancel()
	cl := c.dial()
	blocks := allBlocks(cl, ctx)
	total := 0
	for _, b := range blocks {
		total += len(b.Raw)
	}
	fmt.Printf("scanned %d blocks (%d bytes of raw block data) for %d sensitive strings\n", len(blocks), total, len(terms))
	bad := 0
	for _, term := range terms {
		hits := 0
		var where []string
		for _, b := range blocks {
			if bytes.Contains(b.Raw, []byte(term)) {
				hits++
				where = append(where, fmt.Sprint(b.Number))
			}
		}
		if hits > 0 {
			bad++
			fmt.Printf("  FOUND   %-34s in block(s) %s\n", clip(term, 34), strings.Join(where, ","))
		} else {
			fmt.Printf("  absent  %s\n", clip(term, 34))
		}
	}
	// What the ledger does carry for the private collections: hashes.
	colls := map[string]int{}
	for _, b := range blocks {
		for _, t := range b.Txs {
			for _, ns := range t.RW {
				for _, cr := range ns.Collections {
					colls[cr.Name] += cr.HashedWrites
				}
			}
		}
	}
	var names []string
	for n := range colls {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("  private collection %-18s: %d hashed write(s) in blocks, no plaintext keys or values\n", n, colls[n])
	}
	if bad > 0 {
		fmt.Printf("RESULT: %d sensitive string(s) found in blocks\n", bad)
		os.Exit(2)
	}
	fmt.Println("RESULT: no sensitive string appears in any block")
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// cmdPretty indents the JSON on stdin; text that is not JSON is passed through.
func cmdPretty() {
	in, _ := io.ReadAll(os.Stdin)
	var buf bytes.Buffer
	if err := json.Indent(&buf, bytes.TrimSpace(in), "", "  "); err != nil {
		os.Stdout.Write(in)
		return
	}
	fmt.Println(buf.String())
}
