## 1. Resource windows

- [x] 1.1 Implement mixed provenance and update the contract and documentation.
  Verify: `go test ./internal/pricing -run 'TestGetActualCost|TestCEContract' -count=1` passes with six estimated days in a twenty-day lookback.
  Break check: `go test ./... -count=1` passes including recent resources, expired periods and account totals.
