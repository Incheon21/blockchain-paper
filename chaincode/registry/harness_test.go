package registry

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/cid"
	"github.com/hyperledger/fabric-chaincode-go/v2/shim"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/queryresult"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// penerbit didaftarin lewat contract kaya pas deploy
const (
	itb   = "ITBMSP"
	univB = "UnivBMSP"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// world state yang dipake bareng semua transaksi simulasi. stub-nya langsung nulis, ga ada
// endorsement, mvcc, atau ordering
type ledger struct {
	state   map[string][]byte
	private map[string][]byte // koleksi + "\x00" + key
	purged  []string          // koleksi + "\x00" + key, urut
	sbe     map[string][]byte
	sbeSets map[string]int
	history map[string][]histRec
	events  []recordedEvent
}

type histRec struct {
	txID     string
	ts       time.Time
	value    []byte
	isDelete bool
}

type recordedEvent struct {
	txID, name string
	payload    []byte
}

func newLedger() *ledger {
	return &ledger{
		state: map[string][]byte{}, private: map[string][]byte{},
		sbe: map[string][]byte{}, sbeSets: map[string]int{}, history: map[string][]histRec{},
	}
}

// tampilan ledger dari satu transaksi. tesnya gagal kalo baca key yang baru ditulis di transaksi
// yang sama, soalnya fabric aslinya cuma baca state yang udah commit
type stub struct {
	shim.ChaincodeStubInterface
	t         *testing.T
	led       *ledger
	txID      string
	now       time.Time
	transient map[string][]byte
	written   map[string]bool
	events    []recordedEvent
}

func (s *stub) GetTxID() string                          { return s.txID }
func (s *stub) GetTransient() (map[string][]byte, error) { return s.transient, nil }
func (s *stub) GetTxTimestamp() (*timestamppb.Timestamp, error) {
	return timestamppb.New(s.now), nil
}
func (s *stub) CreateCompositeKey(kind string, attrs []string) (string, error) {
	return shim.CreateCompositeKey(kind, attrs)
}

func (s *stub) GetState(key string) ([]byte, error) {
	if s.written["pub|"+key] {
		s.t.Fatalf("chaincode read %q after writing it in the same transaction; Fabric does not return uncommitted writes", key)
	}
	return s.led.state[key], nil
}

func (s *stub) PutState(key string, value []byte) error {
	s.written["pub|"+key] = true
	s.led.state[key] = append([]byte(nil), value...)
	s.led.history[key] = append(s.led.history[key], histRec{txID: s.txID, ts: s.now, value: append([]byte(nil), value...)})
	return nil
}

func (s *stub) GetStateByPartialCompositeKey(kind string, attrs []string) (shim.StateQueryIteratorInterface, error) {
	prefix, _ := shim.CreateCompositeKey(kind, attrs)
	var keys []string
	for k := range s.led.state {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	it := &kvIter{}
	for _, k := range keys {
		it.items = append(it.items, &queryresult.KV{Key: k, Value: s.led.state[k]})
	}
	return it, nil
}

type kvIter struct {
	items []*queryresult.KV
	pos   int
}

func (i *kvIter) HasNext() bool { return i.pos < len(i.items) }
func (i *kvIter) Close() error  { return nil }
func (i *kvIter) Next() (*queryresult.KV, error) {
	i.pos++
	return i.items[i.pos-1], nil
}

func (s *stub) GetHistoryForKey(key string) (shim.HistoryQueryIteratorInterface, error) {
	it := &histIter{}
	for _, h := range s.led.history[key] {
		it.items = append(it.items, &queryresult.KeyModification{TxId: h.txID, Value: h.value, Timestamp: timestamppb.New(h.ts), IsDelete: h.isDelete})
	}
	return it, nil
}

type histIter struct {
	items []*queryresult.KeyModification
	pos   int
}

func (i *histIter) HasNext() bool { return i.pos < len(i.items) }
func (i *histIter) Close() error  { return nil }
func (i *histIter) Next() (*queryresult.KeyModification, error) {
	i.pos++
	return i.items[i.pos-1], nil
}

func pk(coll, key string) string { return coll + "\x00" + key }

func (s *stub) GetPrivateData(coll, key string) ([]byte, error) {
	if s.written["priv|"+pk(coll, key)] {
		s.t.Fatalf("chaincode read private %s/%s after writing it in the same transaction", coll, key)
	}
	return s.led.private[pk(coll, key)], nil
}
func (s *stub) PutPrivateData(coll, key string, v []byte) error {
	s.written["priv|"+pk(coll, key)] = true
	s.led.private[pk(coll, key)] = append([]byte(nil), v...)
	return nil
}
func (s *stub) DelPrivateData(coll, key string) error {
	s.written["priv|"+pk(coll, key)] = true
	delete(s.led.private, pk(coll, key))
	return nil
}
func (s *stub) PurgePrivateData(coll, key string) error {
	s.written["priv|"+pk(coll, key)] = true
	delete(s.led.private, pk(coll, key))
	s.led.purged = append(s.led.purged, pk(coll, key))
	return nil
}

func (s *stub) SetStateValidationParameter(key string, ep []byte) error {
	s.led.sbe[key] = ep
	s.led.sbeSets[key]++
	return nil
}
func (s *stub) GetStateValidationParameter(key string) ([]byte, error) { return s.led.sbe[key], nil }

func (s *stub) SetEvent(name string, payload []byte) error {
	ev := recordedEvent{txID: s.txID, name: name, payload: append([]byte(nil), payload...)}
	s.events = append(s.events, ev)
	s.led.events = append(s.led.events, ev)
	return nil
}

type testIdentity struct {
	cid.ClientIdentity
	msp, role string
}

func (i *testIdentity) GetMSPID() (string, error) { return i.msp, nil }
func (i *testIdentity) AssertAttributeValue(name, value string) error {
	if name == "role" && i.role == value {
		return nil
	}
	return fmt.Errorf("attribute mismatch")
}

// jaringan simulasi: satu ledger, jam yang bisa diatur, satu kunci oracle per penerbit
type env struct {
	t       *testing.T
	led     *ledger
	now     time.Time
	txn     int
	oracle  map[string]ed25519.PrivateKey // penerbit -> kunci privat yang didaftarin jadi oracleKeyID
	signers map[string]*attestation.Signer
	c       *SmartContract
}

const oracleKeyID = "key-2026-1"

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, led: newLedger(), now: t0, oracle: map[string]ed25519.PrivateKey{},
		signers: map[string]*attestation.Signer{}, c: new(SmartContract)}
	for _, msp := range []string{itb, univB} {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := attestation.NewSigner(msp, oracleKeyID, priv)
		if err != nil {
			t.Fatal(err)
		}
		e.oracle[msp], e.signers[msp] = priv, signer
		if _, err := e.c.RegisterIssuer(e.ctx(RegulatorMSP, RoleGovernanceAdmin), msp); err != nil {
			t.Fatal(err)
		}
		pub := base64.StdEncoding.EncodeToString(signer.PublicKey())
		if _, err := e.c.RegisterOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), msp, oracleKeyID, pub); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// mulai transaksi baru. satu panggilan contract = satu ctx
func (e *env) ctx(msp, role string) *contractapi.TransactionContext {
	return e.ctxT(msp, role, nil)
}

func (e *env) ctxT(msp, role string, transient map[string][]byte) *contractapi.TransactionContext {
	e.txn++
	ctx := new(contractapi.TransactionContext)
	ctx.SetStub(&stub{t: e.t, led: e.led, txID: fmt.Sprintf("tx-%03d", e.txn), now: e.now,
		transient: transient, written: map[string]bool{}})
	ctx.SetClientIdentity(&testIdentity{msp: msp, role: role})
	return ctx
}

func (e *env) withAttestation(msp, role string, raw []byte) *contractapi.TransactionContext {
	return e.ctxT(msp, role, map[string][]byte{AttestationTransientKey: raw})
}

func events(ctx *contractapi.TransactionContext) []recordedEvent { return ctx.GetStub().(*stub).events }

// pura puranya secret oracle, nim-nya sintetis
var holderHMACKey = []byte("test-only-oracle-holder-key")

// sama kaya hitungan oracle: hex(HMAC-SHA256(key, NIM))
func holderRefFor(nim string) string {
	m := hmac.New(sha256.New, holderHMACKey)
	m.Write([]byte(nim))
	return hex.EncodeToString(m.Sum(nil))
}

func digestOf(c string) string { return strings.Repeat(c, 64) }

// atestasi yang mau dibikin. kalo kosong: ISSUE, GRADUATED, pemegang "NIM-1", berlaku 10 menit,
// kunci terdaftar, challenge baru
type att struct {
	purpose   attestation.Purpose
	msp       string
	id, hash  string
	status    attestation.AcademicStatus
	nim       string
	observed  time.Time
	validity  time.Duration
	challenge string
	binding   *attestation.Binding
}

func (e *env) attest(a att) []byte {
	e.t.Helper()
	if a.purpose == "" {
		a.purpose = attestation.PurposeIssue
	}
	if a.msp == "" {
		a.msp = itb
	}
	if a.status == "" {
		a.status = attestation.Graduated
	}
	if a.nim == "" {
		a.nim = "NIM-1"
	}
	if a.observed.IsZero() {
		a.observed = e.now
	}
	if a.validity == 0 {
		a.validity = 10 * time.Minute
	}
	if a.challenge == "" {
		c, err := attestation.NewChallenge()
		if err != nil {
			e.t.Fatal(err)
		}
		a.challenge = c
	}
	b := attestation.Binding{}
	if a.purpose == attestation.PurposeIssue {
		b = attestation.Binding{HolderRef: holderRefFor(a.nim), ClaimsDigest: digestOf("c")}
	}
	if a.binding != nil {
		b = *a.binding
	}
	raw, err := e.signers[a.msp].Sign(attestation.Request{Purpose: a.purpose, IssuerMSP: a.msp, DiplomaID: a.id,
		DocumentDigest: a.hash, Challenge: a.challenge}, a.status, a.observed, a.observed.Add(a.validity), b)
	if err != nil {
		e.t.Fatal(err)
	}
	return raw
}

func (e *env) issue(id, hash, nim string) *Diploma {
	e.t.Helper()
	raw := e.attest(att{id: id, hash: hash, nim: nim})
	d, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), id, hash)
	if err != nil {
		e.t.Fatalf("issue %s: %v", id, err)
	}
	return d
}

func (e *env) replace(oldID, newID, newHash, nim string) (*Diploma, error) {
	raw := e.attest(att{id: newID, hash: newHash, nim: nim})
	return e.c.ReplaceDiploma(e.withAttestation(itb, RoleIssuerAdmin, raw), oldID, newID, newHash, "DOCUMENT_REISSUED")
}

// salinan semua state, buat mastiin panggilan yang ditolak ga nulis apa apa
func (e *env) snapshot() map[string]string {
	out := map[string]string{}
	for k, v := range e.led.state {
		out["pub|"+k] = string(v)
	}
	for k, v := range e.led.private {
		out["priv|"+k] = string(v)
	}
	for k, v := range e.led.sbe {
		out["sbe|"+k] = string(v)
	}
	out["events"] = fmt.Sprint(len(e.led.events))
	out["purged"] = fmt.Sprint(len(e.led.purged))
	return out
}

func sameState(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s, got success", code)
	}
	if !strings.HasPrefix(err.Error(), code+":") {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func (e *env) holderSlot(msp, nim string) (string, bool) {
	v, ok := e.led.private[pk(holdersCollection(msp), holderKey(holderRefFor(nim)))]
	return string(v), ok
}
