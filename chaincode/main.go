// Command diploma-registry runs the diploma registry chaincode.
//
// With CHAINCODE_SERVER_ADDRESS and CHAINCODE_ID set it runs as an external
// chaincode server (Chaincode-as-a-Service): the peer dials this process. With
// neither set it starts the classic way, where the peer launches it and passes
// CORE_PEER_* settings.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/Incheon21/blockchain-paper/chaincode/registry"
	"github.com/hyperledger/fabric-chaincode-go/v2/shim"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

func main() {
	chaincode, err := contractapi.NewChaincode(&registry.SmartContract{})
	if err != nil {
		log.Fatalf("create diploma chaincode: %v", err)
	}
	address, ccid := os.Getenv("CHAINCODE_SERVER_ADDRESS"), os.Getenv("CHAINCODE_ID")
	switch {
	case address == "" && ccid == "":
		if err := chaincode.Start(); err != nil {
			log.Fatalf("start diploma chaincode: %v", err)
		}
	case address == "" || ccid == "":
		log.Fatal("CHAINCODE_SERVER_ADDRESS and CHAINCODE_ID must be set together")
	default:
		tls, err := tlsFromEnv(os.Getenv)
		if err != nil {
			log.Fatalf("chaincode server TLS: %v", err)
		}
		server := &shim.ChaincodeServer{CCID: ccid, Address: address, CC: chaincode, TLSProps: tls}
		if err := server.Start(); err != nil {
			log.Fatalf("start chaincode server: %v", err)
		}
	}
}

// tlsFromEnv reads the chaincode server's TLS settings. TLS is on unless
// CHAINCODE_TLS_DISABLED=true. When on, CHAINCODE_TLS_KEY_FILE and
// CHAINCODE_TLS_CERT_FILE are required; CHAINCODE_CLIENT_CA_CERT_FILE, when
// set, makes the server require a client certificate signed by that CA (the
// peer's), which is the recommended setup. The matching connection.json
// fields are in ccaas/.
func tlsFromEnv(getenv func(string) string) (shim.TLSProperties, error) {
	if strings.EqualFold(getenv("CHAINCODE_TLS_DISABLED"), "true") {
		return shim.TLSProperties{Disabled: true}, nil
	}
	keyFile, certFile := getenv("CHAINCODE_TLS_KEY_FILE"), getenv("CHAINCODE_TLS_CERT_FILE")
	if keyFile == "" || certFile == "" {
		return shim.TLSProperties{}, errors.New("set CHAINCODE_TLS_KEY_FILE and CHAINCODE_TLS_CERT_FILE, or CHAINCODE_TLS_DISABLED=true for a local test")
	}
	read := func(path string) ([]byte, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		return b, nil
	}
	var props shim.TLSProperties
	var err error
	if props.Key, err = read(keyFile); err != nil {
		return props, err
	}
	if props.Cert, err = read(certFile); err != nil {
		return props, err
	}
	if ca := getenv("CHAINCODE_CLIENT_CA_CERT_FILE"); ca != "" {
		if props.ClientCACerts, err = read(ca); err != nil {
			return props, err
		}
	}
	return props, nil
}
