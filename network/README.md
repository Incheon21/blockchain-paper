# Fabric development network

Target: `UniversityMSP` and `AuthorityMSP`, one shared `diplomas` channel, and `diploma-registry` chaincode. Network configuration is not implemented yet.

Before deployment:

1. Pin compatible Fabric binaries/images, Fabric CA, and `fabric-samples` revisions.
2. Start from the official sample test network and explicitly map its organizations to the draft MSP names, or update the deployment and chaincode configuration together. Default sample MSP names differ from this plan.
3. Enroll separate application identities with the planned custom roles.
4. Package, install, approve, and commit the chaincode with the explicit university-and-authority endorsement policy.
5. Run an issuance/verification/revocation smoke test and inspect valid commit results.

Run `make doctor` from the repository root to check local prerequisites. No network is started by the repository's current commands.

The [official test network](https://hyperledger-fabric.readthedocs.io/en/latest/test_network.html) is a development tool, not a production deployment template. Generated identities, network data, and a local `network/fabric-samples/` checkout are ignored by Git.
