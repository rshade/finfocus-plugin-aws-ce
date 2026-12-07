## 1. Configuration and request handling

- [x] 1.1 Test and implement startup parsing, defaults, and setting discovery.
- [x] 1.2 Test and implement Savings Plans and reservation offer queries, including distinct IDs and unchanged amounts.
- [x] 1.3 Test failure isolation and pagination with an unavailable offer.

## 2. Documentation and verification

- [x] 2.1 Document the settings, request multiplier, and page summary.
- [x] 2.2 Run the focused offline tests, full tests and lint, then archive the change.

Verify with `go test ./cmd/plugin ./internal/pricing -run 'Commitment|RecommendationsRequestDefaults|ReservationSourceSelection'`.
Expect the configured pairs and original default request counts to pass.

Break check with `make test` and `make lint`. Check request budgets, credentials,
source isolation, SDK validation, and pagination.
