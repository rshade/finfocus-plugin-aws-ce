## 1. Actual costs

- [x] 1.1 Test and implement per-result provenance and per-day resource results.
- [x] 1.2 Test and implement commitment ids in `contract_applied`.

## 2. Contract commitments

- [x] 2.1 Test and implement `GetContractCommitments`, advertise the capability, and cover it over the wire.

## 3. Documentation and verification

- [x] 3.1 Document the behavior and the IAM action.
- [x] 3.2 Run the full tests and lint, then archive the change.

Verify with `go test ./internal/pricing -run 'GetActualCost|BuildResponse|AggregateCostsByDay|ContractCommitments'`
and `make test-integration`. Expect the per-day, provenance, commitment id, and
paging checks to pass.

Break check with `make test` and `make lint`.
