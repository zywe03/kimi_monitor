package web

import (
	"encoding/csv"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/settings"
	"github.com/AyakuraYuki/balancescope/internal/store"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
)

const testConsolePassword = "local-test-password"

type consoleHarness struct {
	t       *testing.T
	cfg     config.Config
	db      *store.Store
	manager *settings.Manager
	router  http.Handler
	csrf    string
	session *http.Cookie
}

func testConsoleConfig(t *testing.T) config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := []byte("database:\n  dsn: postgres://test.invalid/kimi\nmonitor:\n  interval: 2m\n  low_balance: \"12.345678\"\n  concurrency: 3\n")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(testConsolePassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Web.Enabled = true
	cfg.Web.Username = "admin"
	cfg.Web.PasswordHash = string(hash)
	cfg.WeCom.WebhookURL = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-fallback"
	return cfg
}

func newConsoleHarness(t *testing.T) *consoleHarness {
	t.Helper()
	ctx := t.Context()
	db, err := store.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := testConsoleConfig(t)
	cipher, err := secrets.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := settings.NewManager(ctx, db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(cfg, db, cipher, manager)
	if err != nil {
		t.Fatal(err)
	}
	h := &consoleHarness{
		t:       t,
		cfg:     cfg,
		db:      db,
		manager: manager,
		router:  router,
	}
	login := h.call(http.MethodPost, "/api/login", `{"username":"admin","password":"`+testConsolePassword+`"}`, http.StatusOK)
	var auth struct {
		Token string `json:"csrf_token"`
	}
	decodeResponse(t, login, &auth)
	if auth.Token == "" {
		t.Fatal("login returned an empty CSRF token")
	}
	h.csrf = auth.Token
	h.session = testCookie(t, login, "__Host-kimi_session")
	return h
}

func (h *consoleHarness) call(method, path, body string, want int) *httptest.ResponseRecorder {
	h.t.Helper()
	w := authRequest(h.t, h.router, method, path, body, testOrigin, h.csrf, h.session)
	if w.Code != want {
		h.t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w
}

func decodeResponse(t *testing.T, w *httptest.ResponseRecorder, destination any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), destination); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
}

func (h *consoleHarness) createAccount(platform model.Platform, name, remark string) int64 {
	h.t.Helper()
	body := fmt.Sprintf(`{"platform":%q,"name":%q,"remark":%q}`, platform, name, remark)
	w := h.call(http.MethodPost, "/api/accounts", body, http.StatusCreated)
	var response struct {
		ID int64 `json:"id"`
	}
	decodeResponse(h.t, w, &response)
	if response.ID < 1 {
		h.t.Fatalf("created account has invalid ID %d", response.ID)
	}
	return response.ID
}

func (h *consoleHarness) createKey(accountID int64, apiKey, remark string) int64 {
	h.t.Helper()
	body := fmt.Sprintf(`{"api_key":%q,"remark":%q}`, apiKey, remark)
	path := "/api/accounts/" + strconv.FormatInt(accountID, 10) + "/keys"
	w := h.call(http.MethodPost, path, body, http.StatusCreated)
	var response struct {
		ID        int64 `json:"id"`
		AccountID int64 `json:"account_id"`
	}
	decodeResponse(h.t, w, &response)
	if response.ID < 1 || response.AccountID != accountID {
		h.t.Fatalf("created key response = %+v, want account %d", response, accountID)
	}
	return response.ID
}

type testKeyView struct {
	ID                int64  `json:"id"`
	AccountID         int64  `json:"account_id"`
	Name              string `json:"name"`
	Remark            string `json:"remark"`
	MonitoringEnabled bool   `json:"monitoring_enabled"`
}

type testBalanceView struct {
	Currency         model.Currency `json:"currency"`
	Available        *string        `json:"available"`
	TodayConsumption *string        `json:"today_consumption"`
}

type testAccountView struct {
	ID                int64             `json:"id"`
	Platform          model.Platform    `json:"platform"`
	Name              string            `json:"name"`
	Remark            string            `json:"remark"`
	MonitoringEnabled bool              `json:"monitoring_enabled"`
	Status            string            `json:"status"`
	Keys              []testKeyView     `json:"keys"`
	Balances          []testBalanceView `json:"balances"`
}

type testTotalView struct {
	Currency         model.Currency `json:"currency"`
	Available        string         `json:"available"`
	TodayConsumption *string        `json:"today_consumption"`
}

type testOverview struct {
	Platform        model.Platform    `json:"platform"`
	Accounts        []testAccountView `json:"accounts"`
	Totals          []testTotalView   `json:"totals"`
	Threshold       string            `json:"threshold"`
	USDToCNY        string            `json:"usd_cny_rate"`
	IntervalSeconds int64             `json:"interval_seconds"`
	Estimated       bool              `json:"estimated"`
	Source          string            `json:"source"`
}

func (h *consoleHarness) overview(query string) testOverview {
	h.t.Helper()
	w := h.call(http.MethodGet, "/api/overview"+query, "", http.StatusOK)
	var response testOverview
	decodeResponse(h.t, w, &response)
	return response
}

func findTestAccount(t *testing.T, overview testOverview, id int64) testAccountView {
	t.Helper()
	for _, account := range overview.Accounts {
		if account.ID == id {
			return account
		}
	}
	t.Fatalf("account %d missing from overview %+v", id, overview.Accounts)
	return testAccountView{}
}

func requireDecimalPointer(t *testing.T, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("decimal = %v, want %q", got, want)
	}
}

func TestConsoleRoutes(t *testing.T) {
	h := newConsoleHarness(t)
	if got := authRequest(t, h.router, http.MethodGet, "/api/overview", "", testOrigin, "", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated overview returned %d, want 401", got)
	}
	if got := authRequest(t, h.router, http.MethodGet, "/api/consumption.csv", "", testOrigin, "", nil).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated CSV returned %d, want 401", got)
	}
	if got := authRequest(t, h.router, http.MethodPost, "/api/accounts", `{"platform":"kimi","name":"csrf","remark":""}`, testOrigin, "", h.session).Code; got != http.StatusForbidden {
		t.Fatalf("write without CSRF returned %d, want 403", got)
	}

	if w := h.call(http.MethodGet, "/", "", http.StatusOK); !strings.Contains(w.Body.String(), "<html") {
		t.Fatal("missing embedded index")
	}
	// Vite 产物位于 chunks/ 子目录，必须能随 index.html 一起加载。
	page := h.call(http.MethodGet, "/", "", http.StatusOK).Body.String()
	refs := regexp.MustCompile(`/assets/[A-Za-z0-9._/-]+`).FindAllString(page, -1)
	if len(refs) < 2 {
		t.Fatalf("index references %d assets, want at least 2", len(refs))
	}
	for _, ref := range refs {
		if asset := h.call(http.MethodGet, ref, "", http.StatusOK); asset.Body.Len() == 0 {
			t.Fatalf("%s served an empty body", ref)
		}
	}

	for _, route := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/tokens", `{"api_key":"sk-abcdTESTconsole1234"}`},
		{http.MethodPatch, "/api/tokens/1", `{"remark":"obsolete"}`},
		{http.MethodPut, "/api/tokens/1/monitoring", `{"enabled":false}`},
		{http.MethodDelete, "/api/tokens/1", ""},
	} {
		h.call(route.method, route.path, route.body, http.StatusNotFound)
	}

	const webhookSettings = "/api/settings/webhook"
	checkSource := func(want string) {
		t.Helper()
		body := h.call(http.MethodGet, webhookSettings, "", http.StatusOK).Body.String()
		if strings.Contains(body, "key=") || !strings.Contains(body, `"source":"`+want+`"`) || !strings.Contains(body, `"has_fallback":true`) {
			t.Fatalf("unexpected webhook settings response for %s: %s", want, body)
		}
	}
	checkSource("config")
	h.call(http.MethodPut, webhookSettings, `{"url":"https://example.test/"}`, http.StatusBadRequest)
	h.call(http.MethodPut, webhookSettings, `{"url":"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-custom"}`, http.StatusNoContent)
	checkSource("override")
	h.call(http.MethodDelete, webhookSettings, "", http.StatusNoContent)
	checkSource("config")
}

func TestAccountAndKeyRoutes(t *testing.T) {
	h := newConsoleHarness(t)
	sourceID := h.createAccount(model.PlatformKimi, "source", "source remark")
	targetID := h.createAccount(model.PlatformKimi, "target", "target remark")
	deepSeekID := h.createAccount(model.PlatformDeepSeek, "deepseek", "deepseek remark")
	h.call(http.MethodPost, "/api/accounts", `{"platform":"kimi","name":"source","remark":""}`, http.StatusConflict)
	h.call(http.MethodPost, "/api/accounts", `{"platform":"other","name":"invalid","remark":""}`, http.StatusBadRequest)

	sourcePath := "/api/accounts/" + strconv.FormatInt(sourceID, 10)
	h.call(http.MethodPatch, sourcePath, `{}`, http.StatusBadRequest)
	h.call(http.MethodPatch, sourcePath, `{"name":"","remark":"invalid"}`, http.StatusBadRequest)
	h.call(http.MethodPatch, sourcePath, `{"name":"source-renamed","remark":"updated account"}`, http.StatusNoContent)
	account := findTestAccount(t, h.overview(""), sourceID)
	if account.Name != "source-renamed" || account.Remark != "updated account" || account.Platform != model.PlatformKimi {
		t.Fatalf("account update not visible: %+v", account)
	}

	h.call(http.MethodPut, sourcePath+"/monitoring", `{}`, http.StatusBadRequest)
	h.call(http.MethodPut, "/api/accounts/999/monitoring", `{"enabled":false}`, http.StatusNotFound)
	h.call(http.MethodPut, sourcePath+"/monitoring", `{"enabled":false}`, http.StatusNoContent)
	if account := findTestAccount(t, h.overview(""), sourceID); account.MonitoringEnabled || account.Status != "paused" {
		t.Fatalf("paused account view = %+v", account)
	}
	h.call(http.MethodPut, sourcePath+"/monitoring", `{"enabled":true}`, http.StatusNoContent)
	if account := findTestAccount(t, h.overview(""), sourceID); !account.MonitoringEnabled || account.Status != "pending" {
		t.Fatalf("resumed account view = %+v", account)
	}

	const rawKey = "sk-abcdTESTconsole1234"
	keyID := h.createKey(sourceID, rawKey, "initial")
	h.call(http.MethodPost, sourcePath+"/keys", `{"api_key":"`+rawKey+`","remark":"duplicate"}`, http.StatusConflict)
	keyPath := "/api/keys/" + strconv.FormatInt(keyID, 10)
	h.call(http.MethodPatch, keyPath, `{"remark":"updated","api_key":"replacement"}`, http.StatusBadRequest)
	h.call(http.MethodPatch, keyPath, `{}`, http.StatusBadRequest)
	h.call(http.MethodPatch, keyPath, `{"remark":"key remark"}`, http.StatusNoContent)
	h.call(http.MethodPut, keyPath+"/enabled", `{}`, http.StatusBadRequest)
	h.call(http.MethodPut, "/api/keys/999/enabled", `{"enabled":false}`, http.StatusNotFound)
	h.call(http.MethodPut, keyPath+"/enabled", `{"enabled":false}`, http.StatusNoContent)
	account = findTestAccount(t, h.overview(""), sourceID)
	if len(account.Keys) != 1 || account.Keys[0].Remark != "key remark" || account.Keys[0].MonitoringEnabled || account.Status != "pending" {
		t.Fatalf("disabled key view = %+v", account)
	}
	h.call(http.MethodPut, keyPath+"/enabled", `{"enabled":true}`, http.StatusNoContent)

	targetPath := "/api/accounts/" + strconv.FormatInt(targetID, 10)
	h.call(http.MethodPost, keyPath+"/move", fmt.Sprintf(`{"target_account_id":%d}`, targetID), http.StatusNoContent)
	overview := h.overview("")
	if keys := findTestAccount(t, overview, sourceID).Keys; len(keys) != 0 {
		t.Fatalf("source still has keys after move: %+v", keys)
	}
	target := findTestAccount(t, overview, targetID)
	if len(target.Keys) != 1 || target.Keys[0].AccountID != targetID {
		t.Fatalf("target did not receive key: %+v", target)
	}
	h.call(http.MethodPost, keyPath+"/move", fmt.Sprintf(`{"target_account_id":%d}`, deepSeekID), http.StatusBadRequest)
	h.call(http.MethodPost, keyPath+"/move", fmt.Sprintf(`{"target_account_id":%d}`, sourceID), http.StatusNoContent)
	h.call(http.MethodPost, sourcePath+"/merge", fmt.Sprintf(`{"target_account_id":%d}`, targetID), http.StatusNoContent)
	overview = h.overview("")
	if len(overview.Accounts) != 1 || overview.Accounts[0].ID != targetID || len(overview.Accounts[0].Keys) != 1 || overview.Accounts[0].Keys[0].ID != keyID {
		t.Fatalf("merge did not archive source and move its key: %+v", overview.Accounts)
	}
	h.call(http.MethodPatch, sourcePath, `{"name":"archived","remark":"archived"}`, http.StatusNotFound)

	h.call(http.MethodPatch, targetPath, `{"name":"merged","remark":"merged remark"}`, http.StatusNoContent)
	h.call(http.MethodDelete, targetPath, "", http.StatusNoContent)
	h.call(http.MethodDelete, targetPath, "", http.StatusNotFound)
	if accounts := h.overview("").Accounts; len(accounts) != 0 {
		t.Fatalf("archived Kimi accounts remain visible: %+v", accounts)
	}
	deepSeekPath := "/api/accounts/" + strconv.FormatInt(deepSeekID, 10)
	h.call(http.MethodDelete, deepSeekPath, "", http.StatusNoContent)
	h.call(http.MethodDelete, deepSeekPath, "", http.StatusNotFound)
}

func TestOverviewPlatformsAndCurrencies(t *testing.T) {
	h := newConsoleHarness(t)
	kimiID := h.createAccount(model.PlatformKimi, "Kimi account", "kimi remark")
	deepSeekID := h.createAccount(model.PlatformDeepSeek, "DeepSeek account", "deepseek remark")
	const kimiKey = "sk-abcdTESTconsole1234"
	const deepSeekKey = "ds-TESTconsole123456"
	kimiKeyID := h.createKey(kimiID, kimiKey, "kimi key")
	deepSeekKeyID := h.createKey(deepSeekID, deepSeekKey, "deepseek key")
	now := time.Now().In(config.CST())
	for _, sample := range []struct {
		at       time.Time
		cny, usd int64
	}{
		{now.Add(-time.Minute), 15_000_001, 20_000_000},
		{now, 12_000_000, 18_500_000},
	} {
		batch := model.BalanceBatch{Balances: []model.CurrencyBalance{
			{
				Currency: model.CurrencyCNY,
				Balance:  model.Balance{AvailableMicros: sample.cny},
			},
			{
				Currency: model.CurrencyUSD,
				Balance:  model.Balance{AvailableMicros: sample.usd},
			},
		}}
		if _, err := h.db.RecordSuccess(t.Context(), kimiID, &kimiKeyID, sample.at, batch); err != nil {
			t.Fatal(err)
		}
	}
	for _, sample := range []struct {
		at        time.Time
		available int64
	}{{now.Add(-time.Minute), 8_000_000}, {now, 7_000_000}} {
		batch := model.BalanceBatch{Balances: []model.CurrencyBalance{{
			Currency: model.CurrencyCNY,
			Balance:  model.Balance{AvailableMicros: sample.available},
		}}}
		if _, err := h.db.RecordSuccess(t.Context(), deepSeekID, &deepSeekKeyID, sample.at, batch); err != nil {
			t.Fatal(err)
		}
	}

	response := h.call(http.MethodGet, "/api/overview", "", http.StatusOK)
	if strings.Contains(response.Body.String(), kimiKey) || strings.Contains(response.Body.String(), deepSeekKey) ||
		strings.Contains(response.Body.String(), "ciphertext") || strings.Contains(response.Body.String(), "api_key") {
		t.Fatalf("overview exposed key material: %s", response.Body.String())
	}
	var overview testOverview
	decodeResponse(t, response, &overview)
	if overview.Platform != model.PlatformKimi || overview.Threshold != "12.345678" || overview.IntervalSeconds != 120 ||
		!overview.Estimated || overview.Source != "balance_snapshot_estimate" || len(overview.Accounts) != 1 {
		t.Fatalf("unexpected default overview metadata: %+v", overview)
	}
	account := findTestAccount(t, overview, kimiID)
	if account.Platform != model.PlatformKimi || len(account.Keys) != 1 || account.Keys[0].Name != "sk-abcd****1234" || len(account.Balances) != 2 {
		t.Fatalf("unexpected Kimi account view: %+v", account)
	}
	if account.Balances[0].Currency != model.CurrencyCNY || account.Balances[1].Currency != model.CurrencyUSD {
		t.Fatalf("unexpected balance currencies: %+v", account.Balances)
	}
	requireDecimalPointer(t, account.Balances[0].Available, "12.000000")
	requireDecimalPointer(t, account.Balances[0].TodayConsumption, "3.000001")
	requireDecimalPointer(t, account.Balances[1].Available, "18.500000")
	requireDecimalPointer(t, account.Balances[1].TodayConsumption, "1.500000")
	if len(overview.Totals) != 2 || overview.Totals[0].Currency != model.CurrencyCNY || overview.Totals[1].Currency != model.CurrencyUSD {
		t.Fatalf("unexpected totals: %+v", overview.Totals)
	}
	if overview.Totals[0].Available != "12.000000" || overview.Totals[1].Available != "18.500000" {
		t.Fatalf("totals mixed currencies: %+v", overview.Totals)
	}
	requireDecimalPointer(t, overview.Totals[0].TodayConsumption, "3.000001")
	requireDecimalPointer(t, overview.Totals[1].TodayConsumption, "1.500000")

	deepSeekResponse := h.call(http.MethodGet, "/api/overview?platform=deepseek", "", http.StatusOK)
	if strings.Contains(deepSeekResponse.Body.String(), deepSeekKey) || strings.Contains(deepSeekResponse.Body.String(), "ciphertext") {
		t.Fatalf("DeepSeek overview exposed key material: %s", deepSeekResponse.Body.String())
	}
	var deepSeekOverview testOverview
	decodeResponse(t, deepSeekResponse, &deepSeekOverview)
	if deepSeekOverview.Platform != model.PlatformDeepSeek || len(deepSeekOverview.Accounts) != 1 || deepSeekOverview.Accounts[0].ID != deepSeekID ||
		len(deepSeekOverview.Totals) != 1 || deepSeekOverview.Totals[0].Currency != model.CurrencyCNY || deepSeekOverview.Totals[0].Available != "7.000000" {
		t.Fatalf("unexpected DeepSeek overview: %+v", deepSeekOverview)
	}
	requireDecimalPointer(t, deepSeekOverview.Totals[0].TodayConsumption, "1.000000")
	if explicit := h.overview("?platform=kimi"); explicit.Platform != model.PlatformKimi || len(explicit.Accounts) != 1 || explicit.Accounts[0].ID != kimiID {
		t.Fatalf("explicit Kimi filter failed: %+v", explicit)
	}
	for _, query := range []string{"?platform=", "?platform=invalid", "?platform=kimi&platform=deepseek", "?platform=kimi&platform=kimi"} {
		h.call(http.MethodGet, "/api/overview"+query, "", http.StatusBadRequest)
	}
}

type testConsumptionRow struct {
	Date        string         `json:"date"`
	Platform    model.Platform `json:"platform"`
	AccountID   int64          `json:"account_id"`
	Name        string         `json:"name"`
	Remark      string         `json:"remark"`
	Currency    model.Currency `json:"currency"`
	Consumption *string        `json:"consumption"`
	Estimated   bool           `json:"estimated"`
}

type testConsumption struct {
	Platform  model.Platform       `json:"platform"`
	Source    string               `json:"source"`
	Estimated bool                 `json:"estimated"`
	Rows      []testConsumptionRow `json:"rows"`
}

func TestOverviewConvertsUSDForLowBalance(t *testing.T) {
	h := newConsoleHarness(t)
	accountID := h.createAccount(model.PlatformDeepSeek, "USD account", "")
	keyID := h.createKey(accountID, "ds-TESTconsole123456", "")
	batch := model.BalanceBatch{Balances: []model.CurrencyBalance{{
		Currency: model.CurrencyUSD,
		Balance:  model.Balance{AvailableMicros: 4_000_000},
	}}}
	if _, err := h.db.RecordSuccess(t.Context(), accountID, &keyID, time.Now(), batch); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		rate   string
		status string
	}{
		{rate: "3", status: string(model.HealthNormal)},
		{rate: "2", status: string(model.HealthLow)},
	} {
		body := fmt.Sprintf(`{"interval_seconds":120,"low_balance":"10","concurrency":3,"usd_cny_rate":%q}`, test.rate)
		h.call(http.MethodPut, "/api/settings/monitor", body, http.StatusNoContent)
		overview := h.overview("?platform=deepseek")
		account := findTestAccount(t, overview, accountID)
		if account.Status != test.status || overview.USDToCNY != test.rate+".000000" {
			t.Fatalf("汇率 %s 下概览状态 = %s，期望 %s；metadata = %+v", test.rate, account.Status, test.status, overview)
		}
		requireDecimalPointer(t, account.Balances[0].Available, "4.000000")
	}
}

func TestConsumptionMetadataCSVAndArchivedKeyHistory(t *testing.T) {
	h := newConsoleHarness(t)
	accountID := h.createAccount(model.PlatformKimi, "Kimi primary", "=signed, value")
	keyID := h.createKey(accountID, "sk-abcdTESTconsole1234", "key remark")
	now := time.Now().In(config.CST())
	for _, sample := range []struct {
		at       time.Time
		cny, usd int64
	}{
		{now.Add(-time.Minute), 15_000_001, 20_000_000},
		{now, 12_000_000, 18_500_000},
	} {
		batch := model.BalanceBatch{Balances: []model.CurrencyBalance{
			{
				Currency: model.CurrencyCNY,
				Balance:  model.Balance{AvailableMicros: sample.cny},
			},
			{
				Currency: model.CurrencyUSD,
				Balance:  model.Balance{AvailableMicros: sample.usd},
			},
		}}
		if _, err := h.db.RecordSuccess(t.Context(), accountID, &keyID, sample.at, batch); err != nil {
			t.Fatal(err)
		}
	}
	date := now.Format(time.DateOnly)
	query := "?start=" + date + "&end=" + date + "&platform=kimi"
	dailyResponse := h.call(http.MethodGet, "/api/consumption"+query, "", http.StatusOK)
	var daily testConsumption
	decodeResponse(t, dailyResponse, &daily)
	if daily.Platform != model.PlatformKimi || daily.Source != "balance_snapshot_estimate" || !daily.Estimated || len(daily.Rows) != 2 {
		t.Fatalf("unexpected daily metadata: %+v", daily)
	}
	for index, want := range []struct {
		currency model.Currency
		amount   string
	}{{model.CurrencyCNY, "3.000001"}, {model.CurrencyUSD, "1.500000"}} {
		row := daily.Rows[index]
		if row.Date != date || row.Platform != model.PlatformKimi || row.AccountID != accountID || row.Name != "Kimi primary" ||
			row.Remark != "=signed, value" || row.Currency != want.currency || !row.Estimated {
			t.Fatalf("unexpected daily row %d: %+v", index, row)
		}
		requireDecimalPointer(t, row.Consumption, want.amount)
	}
	var empty testConsumption
	decodeResponse(t, h.call(http.MethodGet, "/api/consumption?start="+date+"&end="+date+"&platform=deepseek", "", http.StatusOK), &empty)
	if empty.Platform != model.PlatformDeepSeek || len(empty.Rows) != 0 {
		t.Fatalf("cross-platform consumption leaked: %+v", empty)
	}
	for _, query := range []string{"?start=" + date + "&end=" + date + "&platform=", "?start=" + date + "&end=" + date + "&platform=other", "?start=" + date + "&end=" + date + "&platform=kimi&platform=kimi"} {
		h.call(http.MethodGet, "/api/consumption"+query, "", http.StatusBadRequest)
	}

	csvResponse := h.call(http.MethodGet, "/api/consumption.csv"+query, "", http.StatusOK)
	filename := "balancescope-kimi-consumption-estimate_" + date + "_" + date + ".csv"
	if disposition := csvResponse.Header().Get("Content-Disposition"); disposition != `attachment; filename="`+filename+`"` {
		t.Fatalf("Content-Disposition = %q, want filename %q", disposition, filename)
	}
	records, err := csv.NewReader(csvResponse.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(accountID, 10)
	wantRecords := [][]string{
		{"日期", "平台", "账号ID", "账号名称", "账号备注", "币种", "当天消耗（估算）", "数据来源"},
		{date, "kimi", id, "Kimi primary", "'=signed, value", "CNY", "3.000001", "balance_snapshot_estimate"},
		{date, "kimi", id, "Kimi primary", "'=signed, value", "USD", "1.500000", "balance_snapshot_estimate"},
	}
	if len(records) != len(wantRecords) {
		t.Fatalf("CSV has %d records, want %d: %q", len(records), len(wantRecords), records)
	}
	for index := range wantRecords {
		if !slices.Equal(records[index], wantRecords[index]) {
			t.Errorf("CSV record %d = %q, want %q", index, records[index], wantRecords[index])
		}
	}

	keyPath := "/api/keys/" + strconv.FormatInt(keyID, 10)
	h.call(http.MethodDelete, keyPath, "", http.StatusNoContent)
	h.call(http.MethodDelete, keyPath, "", http.StatusNotFound)
	if account := findTestAccount(t, h.overview(""), accountID); len(account.Keys) != 0 {
		t.Fatalf("archived key remains visible: %+v", account.Keys)
	}
	afterKeyArchive := h.call(http.MethodGet, "/api/consumption"+query, "", http.StatusOK)
	if afterKeyArchive.Body.String() != dailyResponse.Body.String() {
		t.Fatalf("key archive erased consumption history:\nbefore %s\nafter  %s", dailyResponse.Body.String(), afterKeyArchive.Body.String())
	}
	h.call(http.MethodDelete, "/api/accounts/"+id, "", http.StatusNoContent)
	afterAccountArchive := h.call(http.MethodGet, "/api/consumption"+query, "", http.StatusOK)
	if afterAccountArchive.Body.String() != dailyResponse.Body.String() {
		t.Fatalf("same-day account archive erased consumption history:\nbefore %s\nafter  %s", dailyResponse.Body.String(), afterAccountArchive.Body.String())
	}
}

type testMonitorSettings struct {
	IntervalSeconds int64             `json:"interval_seconds"`
	LowBalance      string            `json:"low_balance"`
	Concurrency     int               `json:"concurrency"`
	USDToCNY        string            `json:"usd_cny_rate"`
	Sources         map[string]string `json:"sources"`
}

func (h *consoleHarness) monitorSettings() testMonitorSettings {
	h.t.Helper()
	w := h.call(http.MethodGet, "/api/settings/monitor", "", http.StatusOK)
	var response testMonitorSettings
	decodeResponse(h.t, w, &response)
	return response
}

func requireMonitorSettings(t *testing.T, got testMonitorSettings, interval int64, lowBalance string, concurrency int, usdToCNY, source string) {
	t.Helper()
	if got.IntervalSeconds != interval || got.LowBalance != lowBalance || got.Concurrency != concurrency || got.USDToCNY != usdToCNY ||
		got.Sources["interval"] != source || got.Sources["low_balance"] != source || got.Sources["concurrency"] != source || got.Sources["usd_cny_rate"] != source {
		t.Fatalf("monitor settings = %+v, want interval=%d low_balance=%s concurrency=%d usd_cny_rate=%s source=%s", got, interval, lowBalance, concurrency, usdToCNY, source)
	}
}

func TestMonitorSettingsLifecycle(t *testing.T) {
	h := newConsoleHarness(t)
	fallback := h.monitorSettings()
	requireMonitorSettings(t, fallback, 120, "12.345678", 3, "7.000000", settings.SourceConfig)

	h.call(http.MethodPut, "/api/settings/monitor", `{"interval_seconds":45,"low_balance":"9.000001","concurrency":7,"usd_cny_rate":"7.25"}`, http.StatusNoContent)
	saved := h.monitorSettings()
	requireMonitorSettings(t, saved, 45, "9.000001", 7, "7.250000", settings.SourceDatabase)
	current := h.manager.Current()
	if current.Interval != 45*time.Second || current.LowBalanceMicros != 9_000_001 || current.Concurrency != 7 || current.USDToCNYMicros != 7_250_000 {
		t.Fatalf("saved settings not active in manager: %+v", current)
	}
	persisted, err := h.db.RuntimeSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantPersisted := map[string]string{
		config.SettingInterval:    "45s",
		config.SettingLowBalance:  "9.000001",
		config.SettingConcurrency: "7",
		config.SettingUSDToCNY:    "7.250000",
	}
	if !maps.Equal(persisted, wantPersisted) {
		t.Fatalf("persisted settings = %v, want %v", persisted, wantPersisted)
	}
	overview := h.overview("")
	if overview.IntervalSeconds != 45 || overview.Threshold != "9.000001" || overview.USDToCNY != "7.250000" {
		t.Fatalf("overview did not use saved settings: %+v", overview)
	}

	for _, body := range []string{
		`{}`,
		`{"interval_seconds":0,"low_balance":"1","concurrency":2,"usd_cny_rate":"7"}`,
		`{"interval_seconds":30,"low_balance":"-0.000001","concurrency":2,"usd_cny_rate":"7"}`,
		`{"interval_seconds":30,"low_balance":"1.0000001","concurrency":2,"usd_cny_rate":"7"}`,
		`{"interval_seconds":30,"low_balance":"1","concurrency":0,"usd_cny_rate":"7"}`,
		`{"interval_seconds":30,"low_balance":"1","concurrency":2,"usd_cny_rate":"0"}`,
		`{"interval_seconds":30,"low_balance":"1","concurrency":2,"usd_cny_rate":"-1"}`,
		`{"interval_seconds":30,"low_balance":"1","concurrency":2,"usd_cny_rate":"7.0000001"}`,
	} {
		h.call(http.MethodPut, "/api/settings/monitor", body, http.StatusBadRequest)
		if got := h.monitorSettings(); got.IntervalSeconds != saved.IntervalSeconds || got.LowBalance != saved.LowBalance ||
			got.Concurrency != saved.Concurrency || got.USDToCNY != saved.USDToCNY || !maps.Equal(got.Sources, saved.Sources) {
			t.Fatalf("invalid settings %s changed values to %+v", body, got)
		}
		after, err := h.db.RuntimeSettings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(after, wantPersisted) {
			t.Fatalf("invalid settings %s changed database values to %v", body, after)
		}
	}

	h.call(http.MethodDelete, "/api/settings/monitor", "", http.StatusNoContent)
	requireMonitorSettings(t, h.monitorSettings(), 120, "12.345678", 3, "7.000000", settings.SourceConfig)
	current = h.manager.Current()
	if current.Interval != 2*time.Minute || current.LowBalanceMicros != 12_345_678 || current.Concurrency != 3 || current.USDToCNYMicros != 7_000_000 {
		t.Fatalf("clear did not restore YAML settings: %+v", current)
	}
	persisted, err = h.db.RuntimeSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 0 {
		t.Fatalf("clear left runtime settings: %v", persisted)
	}
	overview = h.overview("")
	if overview.IntervalSeconds != 120 || overview.Threshold != "12.345678" || overview.USDToCNY != "7.000000" {
		t.Fatalf("overview did not restore YAML settings: %+v", overview)
	}
}

func TestReportRange(t *testing.T) {
	now := time.Date(2026, 4, 1, 1, 0, 0, 0, config.CST())
	for _, pair := range [][2]string{{"2026-03-01", "2026-02-28"}, {"2026-02-31", "2026-03-01"}, {"2020-02-01", "2026-01-01"}, {"2026-04-01", "2026-04-02"}} {
		if _, _, err := dateRange(pair[0], pair[1], now); err == nil {
			t.Errorf("accepted invalid range %q", pair)
		}
	}
	start, end, err := dateRange("2026-03-31", "2026-04-01", now)
	if err != nil || end.Sub(start) != 48*time.Hour || start.UTC().Hour() != 16 {
		t.Errorf("incorrect inclusive Beijing dates: %s, %s, %v", start, end, err)
	}
}
