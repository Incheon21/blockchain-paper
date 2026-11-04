package main

import (
	"log"

	"github.com/Incheon21/blockchain-paper/chaincode/registry"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

func main() {
	chaincode, err := contractapi.NewChaincode(&registry.SmartContract{})
	if err != nil {
		log.Fatalf("create diploma chaincode: %v", err)
	}
	if err := chaincode.Start(); err != nil {
		log.Fatalf("start diploma chaincode: %v", err)
	}
}
