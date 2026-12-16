module github.com/Incheon21/blockchain-paper/oracle

go 1.26.0

require (
	github.com/Incheon21/blockchain-paper/attestation v0.0.0
	github.com/Incheon21/blockchain-paper/siakad-mock v0.0.0
	golang.org/x/text v0.43.0
)

replace github.com/Incheon21/blockchain-paper/attestation => ../attestation

// siakad-mock is used only by the integration tests.
replace github.com/Incheon21/blockchain-paper/siakad-mock => ../siakad-mock
