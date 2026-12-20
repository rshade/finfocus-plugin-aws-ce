package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer"
	"github.com/aws/aws-sdk-go-v2/service/costexplorer/types"
	"github.com/rs/zerolog"
	"github.com/rshade/finfocus-plugin-aws-ce/internal/client"
	"github.com/rshade/finfocus-spec/sdk/go/pluginsdk"
	pbc "github.com/rshade/finfocus-spec/sdk/go/proto/finfocus/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func dayResult(start, end string, estimated bool, key, amount string) types.ResultByTime {
	return types.ResultByTime{
		TimePeriod: &types.DateInterval{Start: aws.String(start), End: aws.String(end)},
		Estimated:  estimated,
		Groups: []types.Group{{
			Keys:    []string{key},
			Metrics: map[string]types.MetricValue{"UnblendedCost": {Amount: aws.String(amount), Unit: aws.String("USD")}},
		}},
	}
}

func threeDayCalc(key string) *Calculator {
	mockAPI := &mockCostExplorerAPI{
		GetCostAndUsageFunc: func(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
			return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []types.ResultByTime{
				dayResult("2026-12-12", "2026-12-13", false, key, "1.00"),
				dayResult("2026-12-13", "2026-12-14", false, key, "2.00"),
				dayResult("2026-12-14", "2026-12-15", true, key, "3.00"),
			}}, nil
		},
	}
	calc := NewCalculatorWithClient(client.NewClientWithAPI(mockAPI, "us-east-1"))
	calc.cache = nil
	return calc
}

func TestGetActualCostResourceLevelReturnsOneBilledResultPerDay(t *testing.T) {
	start, end := recentCostWindow()
	resp, err := threeDayCalc(bareInstanceID).GetActualCost(context.Background(), costRequest(bareInstanceID, "", start, end, nil))
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 3)

	wantCost := []float64{1, 2, 3}
	wantProvenance := []pbc.CostProvenance{
		pbc.CostProvenance_COST_PROVENANCE_BILLED,
		pbc.CostProvenance_COST_PROVENANCE_BILLED,
		pbc.CostProvenance_COST_PROVENANCE_BILLED,
	}
	for i, result := range resp.GetResults() {
		assert.Equal(t, time.Date(2026, 12, 12+i, 0, 0, 0, 0, time.UTC), result.GetTimestamp().AsTime(), "day %d", i)
		assert.InDelta(t, wantCost[i], result.GetCost(), 1e-9, "day %d", i)
		assert.Equal(t, wantProvenance[i], result.GetProvenance(), "day %d", i)
		assert.Nil(t, result.GetFocusRecord(), "no billing account and no commitment means no FOCUS record")
	}
}

func TestGetActualCostTotalsStayAggregatedAndBilledInAnOpenMonth(t *testing.T) {
	start, end := recentCostWindow()
	resp, err := threeDayCalc("Amazon Elastic Compute Cloud - Compute").GetActualCost(context.Background(), costRequest("aws-account-total", "", start, end, nil))
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 1)
	assert.InDelta(t, 6, resp.GetResults()[0].GetCost(), 1e-9)
	assert.Equal(t, pbc.CostProvenance_COST_PROVENANCE_BILLED, resp.GetResults()[0].GetProvenance())
}

func TestGetActualCostFinalizedDaysAreBilled(t *testing.T) {
	mockAPI := pricedCostAPI()
	calc := NewCalculatorWithClient(client.NewClientWithAPI(mockAPI, "us-east-1"))
	calc.cache = nil
	start, end := recentCostWindow()
	resp, err := calc.GetActualCost(context.Background(), costRequest("aws-account-total", "", start, end, nil))
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 1)
	assert.Equal(t, pbc.CostProvenance_COST_PROVENANCE_BILLED, resp.GetResults()[0].GetProvenance())
}

func appliedIDs(t *testing.T, record *pbc.FocusCostRecord) []string {
	t.Helper()
	var document struct {
		Elements []struct {
			ContractCommitmentID string `json:"ContractCommitmentId"`
		} `json:"Elements"`
	}
	require.NoError(t, json.Unmarshal([]byte(record.GetContractApplied()), &document))
	ids := make([]string, 0, len(document.Elements))
	for _, element := range document.Elements {
		ids = append(ids, element.ContractCommitmentID)
	}
	return ids
}

func TestBuildResponseCommitmentRowsNameTheirCommitment(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	base := CostEntry{Timestamp: day, PeriodEnd: day.Add(24 * time.Hour), Amount: 2.5, Currency: "USD", Service: "AmazonEC2", Metric: "AmortizedCost"}

	for _, tc := range []struct {
		name        string
		reservation string
		savings     string
		usage       float64
		wantIDs     []string
		wantRecord  bool
	}{
		{name: "savings plan usage row", savings: savingsPlanKey, usage: 24, wantIDs: []string{savingsPlanKey}, wantRecord: true},
		{name: "reservation usage row", reservation: reservationKey, usage: 24, wantIDs: []string{reservationKey}, wantRecord: true},
		{name: "savings plan fee row", savings: savingsPlanKey, wantIDs: []string{savingsPlanKey}, wantRecord: true},
		{name: "both commitments are all listed", reservation: reservationKey, savings: savingsPlanKey, usage: 24, wantIDs: []string{reservationKey, savingsPlanKey}, wantRecord: true},
		{name: "no commitment", usage: 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := base
			entry.ReservationARN, entry.SavingsPlanARN = tc.reservation, tc.savings
			if tc.usage > 0 {
				entry.HasUsage, entry.UsageAmount, entry.UsageUnit = true, tc.usage, "Hrs"
			}
			resp, err := NewCalculator().buildResponse([]CostEntry{entry}, time.Now().Add(time.Hour), focusAccounts{plugin: "210987654321", resource: "123456789012"}, ec2ResourcePlan(bareInstanceID, "123456789012"))
			require.NoError(t, err)
			require.Len(t, resp.GetResults(), 1)
			record := resp.GetResults()[0].GetFocusRecord()
			if !tc.wantRecord {
				assert.Nil(t, record)
				return
			}
			require.NotNil(t, record)
			require.NoError(t, pluginsdk.ValidateFocusRecord(record))
			assert.Equal(t, tc.wantIDs, appliedIDs(t, record))
			assert.Equal(t, "USD", record.GetBillingCurrency())
			assert.Equal(t, "210987654321", record.GetBillingAccountId())
			assert.Equal(t, "123456789012", record.GetSubAccountId())
		})
	}
}

func TestBuildResponseNamesTheResourceAccountWithoutACommitment(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	entry := CostEntry{Timestamp: day, PeriodEnd: day.Add(24 * time.Hour), Amount: 2.5, Currency: "USD", Service: bareInstanceID}
	resp, err := NewCalculator().buildResponse([]CostEntry{entry}, time.Now().Add(time.Hour), focusAccounts{caller: "999999999999", resource: "123456789012"}, ec2ResourcePlan(bareInstanceID, "123456789012"))
	require.NoError(t, err)
	record := resp.GetResults()[0].GetFocusRecord()
	assert.Equal(t, "999999999999", record.GetBillingAccountId())
	assert.Equal(t, "123456789012", record.GetSubAccountId())
}

func TestBuildResponseKeepsCallerBillingAccountOnCommitmentRows(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	entry := CostEntry{Timestamp: day, PeriodEnd: day.Add(24 * time.Hour), Amount: 2.5, Currency: "USD", Service: "AmazonEC2", SavingsPlanARN: savingsPlanKey, HasUsage: true, UsageAmount: 24, UsageUnit: "Hrs"}
	resp, err := NewCalculator().buildResponse([]CostEntry{entry}, time.Now().Add(time.Hour), focusAccounts{caller: "999999999999", plugin: "210987654321", resource: "123456789012"}, costQueryPlan{})
	require.NoError(t, err)
	record := resp.GetResults()[0].GetFocusRecord()
	assert.Equal(t, "999999999999", record.GetBillingAccountId())
	assert.Equal(t, "123456789012", record.GetSubAccountId())
	assert.Equal(t, []string{savingsPlanKey}, appliedIDs(t, record))
}

func TestAggregateCostsByDayKeepsDaysApartAndMergesWithinADay(t *testing.T) {
	rows := []client.CostResult{
		costRow("2026-12-12", "1.00", false),
		costRow("2026-12-12", "0.50", false),
		costRow("2026-12-13", "2.00", true),
	}
	entries, err := aggregateCostsByDay(rows)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.InDelta(t, 1.5, entries[0].Amount, 1e-9)
	assert.False(t, entries[0].Estimated)
	assert.InDelta(t, 2, entries[1].Amount, 1e-9)
	assert.True(t, entries[1].Estimated)

	merged, err := aggregateCosts(rows)
	require.NoError(t, err)
	assert.Len(t, merged, 1)
}

func costRow(day, amount string, estimated bool) client.CostResult {
	start, _ := time.Parse(time.DateOnly, day)
	exact, _ := new(big.Rat).SetString(amount)
	return client.CostResult{AmountExact: exact, Currency: "USD", ServiceName: bareInstanceID, Estimated: estimated, StartDate: start, EndDate: start.Add(24 * time.Hour)}
}

func TestBuildResponseNeverInventsABillingAccount(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	entry := CostEntry{Timestamp: day, PeriodEnd: day.Add(24 * time.Hour), Amount: 2.5, Currency: "USD", Service: "AmazonEC2", SavingsPlanARN: savingsPlanKey}
	resp, err := NewCalculator().buildResponse([]CostEntry{entry}, time.Now().Add(time.Hour), focusAccounts{resource: "123456789012"}, ec2ResourcePlan(bareInstanceID, "123456789012"))
	require.NoError(t, err)
	assert.Nil(t, resp.GetResults()[0].GetFocusRecord())
}

func TestResourceLevelDayResultsSumToTheAggregatedAmountAndStayInsideTheirDay(t *testing.T) {
	rows := make([]client.CostResult, 0, 12)
	for i := range 12 {
		// Days 0-5 are closed-month (Estimated: false); days 6-11 are open-month (Estimated: true).
		day := time.Date(2026, 12, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		rows = append(rows, costRow(day, "0.2496", i >= 6))
	}
	days, err := aggregateCostsByDay(rows)
	require.NoError(t, err)
	merged, err := aggregateCosts(rows)
	require.NoError(t, err)
	require.Len(t, merged, 1)

	sum := 0.0
	for _, d := range days {
		sum += d.Amount
	}
	assert.InDelta(t, merged[0].Amount, sum, 1e-9)

	resp, err := NewCalculator().buildResponse(days, time.Now().Add(time.Hour), focusAccounts{caller: "123456789012"}, ec2ResourcePlan(bareInstanceID, "123456789012"))
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 12)
	for i, result := range resp.GetResults() {
		dayStart := time.Date(2026, 12, 1+i, 0, 0, 0, 0, time.UTC)
		record := result.GetFocusRecord()
		require.NotNil(t, record)
		assert.Equal(t, dayStart, result.GetTimestamp().AsTime())
		assert.Equal(t, dayStart, record.GetChargePeriodStart().AsTime())
		assert.Equal(t, dayStart.Add(24*time.Hour), record.GetChargePeriodEnd().AsTime())
		assert.Equal(t, pbc.CostProvenance_COST_PROVENANCE_BILLED, result.GetProvenance())
	}
}

func TestResourceLevelFollowsCostExplorerPagination(t *testing.T) {
	calls := 0
	mockAPI := &mockCostExplorerAPI{
		GetCostAndUsageFunc: func(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
			calls++
			if calls == 1 {
				return &costexplorer.GetCostAndUsageOutput{
					ResultsByTime: []types.ResultByTime{dayResult("2026-12-12", "2026-12-13", false, bareInstanceID, "1.00")},
					NextPageToken: aws.String("p2"),
				}, nil
			}
			return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []types.ResultByTime{dayResult("2026-12-13", "2026-12-14", false, bareInstanceID, "2.00")}}, nil
		},
	}
	calc := NewCalculatorWithClient(client.NewClientWithAPI(mockAPI, "us-east-1"))
	calc.cache = nil
	start, end := recentCostWindow()
	resp, err := calc.GetActualCost(context.Background(), costRequest(bareInstanceID, "", start, end, nil))
	require.NoError(t, err)
	assert.Len(t, resp.GetResults(), 2)
}

func TestFocusRecordsNeverCarryAPlaceholderAccount(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	entry := CostEntry{Timestamp: day, PeriodEnd: day.Add(24 * time.Hour), Amount: 1, Currency: "USD", Service: "AmazonEC2", SavingsPlanARN: savingsPlanKey}

	_, err := focusFor(entry, costQueryPlan{})
	require.Error(t, err, "focusFor must refuse an empty account")

	for _, tc := range []struct {
		name     string
		accounts focusAccounts
		want     string
	}{
		{"caller account", focusAccounts{caller: "111111111111"}, "111111111111"},
		{"plugin account", focusAccounts{plugin: "210987654321"}, "210987654321"},
		{"arn account alone", focusAccounts{resource: "123456789012"}, ""},
		{"none", focusAccounts{}, ""},
	} {
		resp, err := NewCalculator().buildResponse([]CostEntry{entry}, time.Now().Add(time.Hour), tc.accounts, costQueryPlan{})
		require.NoError(t, err, tc.name)
		record := resp.GetResults()[0].GetFocusRecord()
		if tc.want == "" {
			assert.Nil(t, record, tc.name)
			continue
		}
		require.NotNil(t, record, tc.name)
		assert.Equal(t, tc.want, record.GetBillingAccountId(), tc.name)
		assert.Empty(t, record.GetSubAccountId(), tc.name)
		require.NoError(t, pluginsdk.ValidateFocusRecord(record), tc.name)
	}
}

func TestRecordAccountResolvesThePluginAccountOnlyForCommitmentRows(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	calls := 0
	calc := NewCalculator()
	calc.accountID = func(context.Context) (string, error) { calls++; return "210987654321", nil }
	commit := []CostEntry{{SavingsPlanARN: savingsPlanKey}}
	plain := []CostEntry{{Service: "AmazonEC2"}}
	log := zerolog.Nop()
	ctx := context.Background()

	account := func(caller string, costs []CostEntry, perRequest bool) string {
		got, err := calc.recordAccount(ctx, log, nil, caller, costs, perRequest)
		require.NoError(t, err)
		return got
	}

	assert.Equal(t, "210987654321", account("", commit, false))
	assert.Equal(t, 1, calls)
	assert.Empty(t, account("", plain, false))
	assert.Empty(t, account("999999999999", commit, false), "a caller account needs no lookup")
	assert.Empty(t, account("", commit, true), "host credentials never use the plugin account")
	assert.Equal(t, 1, calls)

	calc.accountID = func(context.Context) (string, error) { return "", errors.New("sts down") }
	got, err := calc.recordAccount(ctx, log, nil, "", commit, false)
	require.Error(t, err)
	assert.Empty(t, got)
}

func commitmentRPCCalc(t *testing.T, groupKey string) *Calculator {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		target := r.Header.Get("X-Amz-Target")
		switch target[strings.LastIndex(target, ".")+1:] {
		case "GetDimensionValues":
			var input costexplorer.GetDimensionValuesInput
			_ = json.NewDecoder(r.Body).Decode(&input)
			values := []map[string]any{}
			if input.Dimension == types.DimensionSavingsPlanArn {
				values = append(values, map[string]any{"Value": savingsPlanKey})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"DimensionValues": values})
		default:
			var input costexplorer.GetCostAndUsageInput
			_ = json.NewDecoder(r.Body).Decode(&input)
			start, _ := time.Parse(time.DateOnly, *input.TimePeriod.Start)
			metrics := map[string]any{"UnblendedCost": map[string]string{"Amount": "1.00", "Unit": "USD"}, "AmortizedCost": map[string]string{"Amount": "1.00", "Unit": "USD"}}
			group := map[string]any{"Keys": []string{groupKey}, "Metrics": metrics}
			period := map[string]any{"TimePeriod": map[string]string{"Start": start.Format(time.DateOnly), "End": start.AddDate(0, 0, 1).Format(time.DateOnly)}, "Groups": []map[string]any{group}}
			_ = json.NewEncoder(w).Encode(map[string]any{"ResultsByTime": []map[string]any{period}})
		}
	}))
	t.Cleanup(server.Close)
	ce, err := client.NewClient(context.Background(), client.Config{Region: "us-east-1", BaseEndpoint: server.URL, AccessKeyID: "test", SecretAccessKey: "test"})
	require.NoError(t, err)
	calc := NewCalculatorWithClient(ce)
	calc.cache = nil
	calc.accountID = func(context.Context) (string, error) { return "210987654321", nil }
	return calc
}

func commitmentRecords(t *testing.T, calc *Calculator) []*pbc.FocusCostRecord {
	t.Helper()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	resp, err := calc.GetActualCost(context.Background(), costRequest("aws-account-total", "", start, start.Add(24*time.Hour), nil))
	require.NoError(t, err)
	var records []*pbc.FocusCostRecord
	for _, result := range resp.GetResults() {
		if record := result.GetFocusRecord(); record != nil {
			records = append(records, record)
		}
	}
	return records
}

func TestGetActualCostCommitmentRowsTakeThePluginAccountWhenNoneIsSent(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	records := commitmentRecords(t, commitmentRPCCalc(t, "AmazonEC2"))
	require.Len(t, records, 1, "only the commitment row has a FOCUS record")
	assert.Equal(t, "210987654321", records[0].GetBillingAccountId())
	assert.Equal(t, []string{savingsPlanKey}, appliedIDs(t, records[0]))
	require.NoError(t, pluginsdk.ValidateFocusRecord(records[0]))

	t.Setenv(AccountIDEnv, "111122223333")
	records = commitmentRecords(t, commitmentRPCCalc(t, "AmazonEC2"))
	require.Len(t, records, 1)
	assert.Equal(t, "111122223333", records[0].GetBillingAccountId(), "the configured account wins over STS")

	t.Setenv(AccountIDEnv, "unknown")
	assert.Empty(t, commitmentRecords(t, commitmentRPCCalc(t, "AmazonEC2")), "a malformed configured account is reported, not used")
}

func TestGetActualCostLinkedAccountARNIsTheSubAccountNotTheBillingAccount(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	start, end := recentCostWindow()
	arn := "arn:aws:ec2:us-east-1:123456789012:instance/" + bareInstanceID

	resp, err := commitmentRPCCalc(t, bareInstanceID).GetActualCost(context.Background(), costRequest(bareInstanceID, arn, start, end, nil))
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetResults())
	record := resp.GetResults()[0].GetFocusRecord()
	require.NotNil(t, record)
	assert.Equal(t, "210987654321", record.GetBillingAccountId())
	assert.Equal(t, "123456789012", record.GetSubAccountId())
	assert.Equal(t, []string{savingsPlanKey}, appliedIDs(t, record))
	require.NoError(t, pluginsdk.ValidateFocusRecord(record))
}

func TestCachedCommitmentRowKeepsTheAccountItWasFetchedWith(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	calc := commitmentRPCCalc(t, "AmazonEC2")
	calc.cache = newMemoryCacheManager(time.Hour)
	records := commitmentRecords(t, calc)
	require.Len(t, records, 1)
	require.Equal(t, "210987654321", records[0].GetBillingAccountId())

	calc.accountID = func(context.Context) (string, error) { return "333333333333", nil }
	records = commitmentRecords(t, calc)
	require.Len(t, records, 1)
	assert.Equal(t, "210987654321", records[0].GetBillingAccountId())
}

func TestCommitmentRowAccountComesFromTheCredentialsThatReadTheCost(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := "333333333333"
		if strings.Contains(r.Header.Get("Authorization"), "Credential=test/") {
			account = "210987654321"
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Account>` + account + `</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`))
	}))
	defer sts.Close()
	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
	calc := commitmentRPCCalc(t, "AmazonEC2")
	calc.accountID = nil

	t.Setenv("AWS_ACCESS_KEY_ID", "retargeted")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "retargeted")
	records := commitmentRecords(t, calc)
	require.Len(t, records, 1)
	assert.Equal(t, "210987654321", records[0].GetBillingAccountId())
}

func TestCachedCommitmentRowFromAPayerRequestLendsNoAccount(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	calc := commitmentRPCCalc(t, "AmazonEC2")
	calc.cache = newMemoryCacheManager(time.Hour)
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	req := costRequest("aws-account-total", "", start, start.Add(24*time.Hour), nil)
	req.BillingAccountId = "999999999999"
	_, err := calc.GetActualCost(context.Background(), req)
	require.NoError(t, err)

	records := commitmentRecords(t, calc)
	require.Len(t, records, 1)
	assert.Equal(t, "210987654321", records[0].GetBillingAccountId())
}

func TestFailedAccountLookupIsCachedOnlyBriefly(t *testing.T) {
	t.Setenv(AccountIDEnv, "")
	calc := commitmentRPCCalc(t, "AmazonEC2")
	calc.cache = newMemoryCacheManager(time.Hour)
	calc.accountID = func(context.Context) (string, error) { return "", errors.New("sts down") }
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	resp, err := calc.GetActualCost(context.Background(), costRequest("aws-account-total", "", start, start.Add(24*time.Hour), nil))
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetResults())
	assert.WithinDuration(t, time.Now().Add(recentCostTTL), resp.GetResults()[0].GetExpiresAt().AsTime(), time.Minute)
}

func TestGetActualCostAcrossRetention(t *testing.T) {
	now := time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
	api := &mockCostExplorerAPI{GetCostAndUsageFunc: func(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
		firstDay := dayResult("2026-12-06", "2026-12-07", true, bareInstanceID, "4")
		// A separate volume charge adds cost without adding a billed date.
		firstDay.Groups = append(firstDay.Groups, types.Group{
			Keys:    []string{"vol-0123456789abcdef0"},
			Metrics: map[string]types.MetricValue{"UnblendedCost": {Amount: aws.String("1"), Unit: aws.String("USD")}},
		})
		return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []types.ResultByTime{
			firstDay,
			dayResult("2026-12-08", "2026-12-09", true, bareInstanceID, "0"),
			dayResult("2026-12-20", "2026-12-21", true, bareInstanceID, "0.5"),
		}}, nil
	}}
	calc, _ := cachedCalc(t, api)
	calc.now = func() time.Time { return now }
	var req *pbc.GetActualCostRequest
	for _, count := range []int{6, 2} {
		req = costRequest(bareInstanceID, "", now.AddDate(0, 0, -14-count), now, nil)
		resp, err := calc.GetActualCost(context.Background(), req)
		require.NoError(t, err)
		require.Len(t, resp.GetResults(), count+4)
		var total float64
		for i, row := range resp.GetResults() {
			total += row.GetCost()
			if i < count {
				assert.Equal(t, now.Truncate(24*time.Hour).AddDate(0, 0, i-14-count), row.GetTimestamp().AsTime())
				assert.Equal(t, 2.5, row.GetCost())
				assert.Equal(t, pbc.CostProvenance_COST_PROVENANCE_ESTIMATED, row.GetProvenance())
			} else {
				assert.Equal(t, pbc.CostProvenance_COST_PROVENANCE_BILLED, row.GetProvenance())
			}
		}
		assert.Equal(t, 5.5+2.5*float64(count), total)
	}
	require.Len(t, api.resourceCalls, 1)
	assert.Equal(t, "2026-12-06", aws.ToString(api.resourceCalls[0].TimePeriod.Start))
	empty, _ := newEmptyResourceCalc()
	empty.now = calc.now
	_, err := empty.GetActualCost(context.Background(), req)
	const missingRate = "no completed day with billed data"
	assertInvalidArgument(t, err, missingRate)

	todayOnly, _ := cachedCalc(t, &mockCostExplorerAPI{GetCostAndUsageFunc: func(context.Context, *costexplorer.GetCostAndUsageInput, ...func(*costexplorer.Options)) (*costexplorer.GetCostAndUsageOutput, error) {
		return &costexplorer.GetCostAndUsageOutput{ResultsByTime: []types.ResultByTime{
			dayResult("2026-12-20", "2026-12-21", true, bareInstanceID, "0.5"),
		}}, nil
	}})
	todayOnly.now = calc.now
	_, err = todayOnly.GetActualCost(context.Background(), req)
	assertInvalidArgument(t, err, missingRate)
}
