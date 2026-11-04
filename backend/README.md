# Gateway backend

Reserved for the TypeScript service connecting the verification UI and university workflow to Fabric Gateway. No Node package or application has been created yet.

The service will:

- Authenticate university users and use appropriately scoped Fabric identities.
- Submit writes and wait for valid commit status before reporting success.
- Evaluate minimal verification queries without exposing an enumeration endpoint.
- Accept a client-computed PDF digest so employers need not upload diploma files.
- Reconcile off-chain PDF/database records with committed ledger transactions.

Pin the Gateway client and application dependencies when implementing the service. Keep credentials and wallets outside version control. See [the contract plan](../SMART_CONTRACT_PLAN.md) for APIs and permission boundaries.
