package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/archiveworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/receiptworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/audit"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func newHTTPFixture(t *testing.T) (*testsupport.Fixture, *httptest.Server) {
	t.Helper()
	f := testsupport.New(t)
	server := New(Dependencies{Store: f.Store, Auth: f.Auth, Catalog: f.Catalog, Exchange: f.Exchange, Usage: f.Usage, Receipt: f.Receipt, Governance: f.Governance, Audit: auditService(f), Now: f.Clock.Now})
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return f, httpServer
}

func auditService(f *testsupport.Fixture) *audit.Service { return audit.New(f.Store) }

func requestJSON(t *testing.T, client *http.Client, method, url, token string, body any, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request %s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	value := map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatalf("decode response (%d): %s: %v", resp.StatusCode, data, err)
		}
	}
	return resp, value
}

func loginHTTP(t *testing.T, client *http.Client, base, email, password string) (string, map[string]any) {
	resp, value := requestJSON(t, client, http.MethodPost, base+"/v1/auth/login", "", map[string]string{"email": email, "password": password}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status=%d body=%v", resp.StatusCode, value)
	}
	token, _ := value["token"].(string)
	if token == "" {
		t.Fatalf("missing login token: %v", value)
	}
	return token, value
}

func TestHealthReadinessAndRequestIDMiddleware(t *testing.T) {
	_, server := newHTTPFixture(t)
	client := server.Client()
	for _, path := range []string{"/healthz", "/readyz"} {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Request-ID", "fixed-request")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s status=%d", path, resp.StatusCode)
		}
		if resp.Header.Get("X-Request-ID") != "fixed-request" {
			t.Errorf("%s request id=%q", path, resp.Header.Get("X-Request-ID"))
		}
		resp.Body.Close()
	}
}

func TestHTTPAuthenticationAndStableErrorContract(t *testing.T) {
	_, server := newHTTPFixture(t)
	client := server.Client()
	resp, body := requestJSON(t, client, http.MethodGet, server.URL+"/v1/datasets", "", nil, map[string]string{"X-Request-ID": "auth-error"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d body=%v", resp.StatusCode, body)
	}
	if body["code"] != "unauthorized" || body["request_id"] != "auth-error" || body["message"] == "" {
		t.Fatalf("error contract=%v", body)
	}
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/auth/login", "", []string{"bad"}, nil)
	if resp.StatusCode != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Fatalf("invalid JSON status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/auth/login", "", map[string]string{"email": "nobody@example.test", "password": "bad"}, nil)
	if resp.StatusCode != http.StatusUnauthorized || body["code"] != "unauthorized" {
		t.Fatalf("bad credentials status=%d body=%v", resp.StatusCode, body)
	}
}

func TestHTTPLoginLogoutAndRevokedToken(t *testing.T) {
	f, server := newHTTPFixture(t)
	client := server.Client()
	token, login := loginHTTP(t, client, server.URL, "publisher@example.test", "publisher-password")
	principal, ok := login["principal"].(map[string]any)
	if !ok || principal["role"] != string(domain.RolePublisher) {
		t.Fatalf("login principal=%v", login["principal"])
	}
	resp, body := requestJSON(t, client, http.MethodPost, server.URL+"/v1/auth/logout", token, nil, nil)
	if resp.StatusCode != http.StatusOK || body["status"] != "revoked" {
		t.Fatalf("logout status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodGet, server.URL+"/v1/datasets", token, nil, nil)
	if resp.StatusCode != http.StatusUnauthorized || body["code"] != "unauthorized" {
		t.Fatalf("revoked request status=%d body=%v", resp.StatusCode, body)
	}
	if _, err := f.Auth.Authenticate(context.Background(), token); !errors.Is(err, apperror.ErrUnauthorized) {
		t.Fatalf("repository accepted revoked token: %v", err)
	}
}

func TestHTTPDatasetWorkflowAndOwnership(t *testing.T) {
	f, server := newHTTPFixture(t)
	client := server.Client()
	publisherToken, _ := loginHTTP(t, client, server.URL, "publisher@example.test", "publisher-password")
	consumerToken, _ := loginHTTP(t, client, server.URL, "consumer@example.test", "consumer-password")
	resp, datasetBody := requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets", publisherToken, map[string]any{"name": "HTTP产品", "description": "通过 HTTP 发布", "industry": "energy", "daily_quota": 25}, map[string]string{"X-Request-ID": "dataset-create"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status=%d body=%v", resp.StatusCode, datasetBody)
	}
	id, _ := datasetBody["id"].(float64)
	version, _ := datasetBody["version"].(float64)
	resp, _ = requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets/"+strconv.Itoa(int(id))+"/transition", consumerToken, map[string]any{"version": version, "next": "review"}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("consumer transition status=%d", resp.StatusCode)
	}
	resp, body := requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets/"+strconv.Itoa(int(id))+"/transition", publisherToken, map[string]any{"version": version, "next": "review"}, nil)
	if resp.StatusCode != http.StatusOK || body["status"] != "review" {
		t.Fatalf("review status=%d body=%v", resp.StatusCode, body)
	}
	version++
	stewardToken, _ := loginHTTP(t, client, server.URL, "steward@example.test", "correct-horse-battery")
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets/"+strconv.Itoa(int(id))+"/transition", stewardToken, map[string]any{"version": version, "next": "published"}, nil)
	if resp.StatusCode != http.StatusOK || body["status"] != "published" {
		t.Fatalf("publish status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodGet, server.URL+"/v1/datasets/"+strconv.Itoa(int(id)), consumerToken, nil, nil)
	if resp.StatusCode != http.StatusOK || body["name"] != "HTTP产品" {
		t.Fatalf("get published status=%d body=%v", resp.StatusCode, body)
	}
	if f.Clock.Now().IsZero() {
		t.Fatal("fixture clock unexpectedly zero")
	}
}

func TestHTTPAccessRequestIdempotencyApprovalAndAudit(t *testing.T) {
	f, server := newHTTPFixture(t)
	client := server.Client()
	publisherToken, _ := loginHTTP(t, client, server.URL, "publisher@example.test", "publisher-password")
	consumerToken, _ := loginHTTP(t, client, server.URL, "consumer@example.test", "consumer-password")
	stewardToken, _ := loginHTTP(t, client, server.URL, "steward@example.test", "correct-horse-battery")
	resp, dataset := requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets", publisherToken, map[string]any{"name": "审批产品", "description": "审批测试", "industry": "water", "daily_quota": 30}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("dataset create=%d", resp.StatusCode)
	}
	id := int(dataset["id"].(float64))
	version := int(dataset["version"].(float64))
	for _, step := range []struct{ token, next string }{{publisherToken, "review"}, {stewardToken, "published"}} {
		resp, body := requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets/"+strconv.Itoa(id)+"/transition", step.token, map[string]any{"version": version, "next": step.next}, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("transition %s status=%d body=%v", step.next, resp.StatusCode, body)
		}
		version++
	}
	input := map[string]any{"dataset_id": id, "purpose": "跨行业研究", "quota": 5, "valid_from": f.Clock.Now().Add(time.Hour), "valid_until": f.Clock.Now().Add(2 * time.Hour)}
	headers := map[string]string{"Idempotency-Key": "http-idempotency"}
	resp, request := requestJSON(t, client, http.MethodPost, server.URL+"/v1/access-requests", consumerToken, input, headers)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("access create=%d body=%v", resp.StatusCode, request)
	}
	reqID := int(request["id"].(float64))
	reqVersion := int(request["version"].(float64))
	resp, replay := requestJSON(t, client, http.MethodPost, server.URL+"/v1/access-requests", consumerToken, input, headers)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Idempotency-Replayed") != "true" || replay["id"] != request["id"] {
		t.Fatalf("replay status=%d header=%q body=%v", resp.StatusCode, resp.Header.Get("Idempotency-Replayed"), replay)
	}
	resp, approval := requestJSON(t, client, http.MethodPost, server.URL+"/v1/access-requests/"+strconv.Itoa(reqID)+"/approve", stewardToken, map[string]any{"version": reqVersion}, nil)
	if resp.StatusCode != http.StatusOK || approval["grant"] == nil || approval["delivery"] == nil {
		t.Fatalf("approval status=%d body=%v", resp.StatusCode, approval)
	}
	resp, auditBody := requestJSON(t, client, http.MethodGet, server.URL+"/v1/audit?limit=50&organization_id="+strconv.FormatInt(f.Consumer.Organization, 10), stewardToken, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("audit status=%d body=%v", resp.StatusCode, auditBody)
	}
	if total, _ := auditBody["total"].(float64); total < 2 {
		t.Fatalf("audit total=%v body=%v", total, auditBody)
	}
}

func TestHTTPDeliveryReceiptAndAuthorizationGovernanceWorkflows(t *testing.T) {
	f, server := newHTTPFixture(t)
	client := server.Client()
	consumerToken, _ := loginHTTP(t, client, server.URL, "consumer@example.test", "consumer-password")
	stewardToken, _ := loginHTTP(t, client, server.URL, "steward@example.test", "correct-horse-battery")
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 6, "http-lifecycle")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "http-lifecycle-approve")
	if err != nil {
		t.Fatalf("approve grant: %v", err)
	}
	if err := worker.New(f.Store, f.Clock, worker.Config{Owner: "http-delivery", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("complete delivery: %v", err)
	}
	resp, submitted := requestJSON(t, client, http.MethodPost, server.URL+"/v1/delivery-receipts", consumerToken, map[string]any{
		"delivery_job_id": approved.Delivery.ID, "grant_id": approved.Grant.ID, "claimed_amount": 6, "checksum": "0123456789abcdef0123456789abcdef",
	}, map[string]string{"X-Request-ID": "http-receipt"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("receipt submit status=%d body=%v", resp.StatusCode, submitted)
	}
	receiptBody, ok := submitted["receipt"].(map[string]any)
	if !ok || receiptBody["id"] == nil {
		t.Fatalf("receipt response=%v", submitted)
	}
	receiptID := int(receiptBody["id"].(float64))
	if err := receiptworker.New(f.Store, f.Clock, receiptworker.Config{Owner: "http-reconciler", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("reconcile receipt: %v", err)
	}
	resp, verified := requestJSON(t, client, http.MethodGet, server.URL+"/v1/delivery-receipts/"+strconv.Itoa(receiptID), consumerToken, nil, nil)
	if resp.StatusCode != http.StatusOK || verified["status"] != string(domain.ReceiptVerified) {
		t.Fatalf("receipt get status=%d body=%v", resp.StatusCode, verified)
	}
	grantPath := server.URL + "/v1/grants/" + strconv.FormatInt(approved.Grant.ID, 10)
	resp, closure := requestJSON(t, client, http.MethodPost, grantPath+"/closure", consumerToken, map[string]string{"reason": "数据使用项目结束后申请关闭授权"}, map[string]string{"X-Request-ID": "http-closure"})
	if resp.StatusCode != http.StatusAccepted || closure["lifecycle"] == nil || closure["archive_job"] == nil {
		t.Fatalf("closure status=%d body=%v", resp.StatusCode, closure)
	}
	if err := archiveworker.New(f.Store, f.Clock, archiveworker.Config{Owner: "http-closer", Lease: time.Minute, Retention: 24 * time.Hour}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("close authorization: %v", err)
	}
	resp, lifecycle := requestJSON(t, client, http.MethodGet, grantPath+"/lifecycle", consumerToken, nil, nil)
	if resp.StatusCode != http.StatusOK || lifecycle["status"] != string(domain.AuthorizationClosed) {
		t.Fatalf("lifecycle status=%d body=%v", resp.StatusCode, lifecycle)
	}
	version := int(lifecycle["version"].(float64))
	resp, early := requestJSON(t, client, http.MethodPost, grantPath+"/archive", stewardToken, map[string]int{"version": version}, nil)
	if resp.StatusCode != http.StatusConflict || early["code"] != "conflict" {
		t.Fatalf("early archive status=%d body=%v", resp.StatusCode, early)
	}
	f.Clock.Advance(24*time.Hour + time.Second)
	stewardToken, _ = loginHTTP(t, client, server.URL, "steward@example.test", "correct-horse-battery")
	resp, archived := requestJSON(t, client, http.MethodPost, grantPath+"/archive", stewardToken, map[string]int{"version": version}, nil)
	if resp.StatusCode != http.StatusOK || archived["status"] != string(domain.AuthorizationArchived) {
		t.Fatalf("archive status=%d body=%v", resp.StatusCode, archived)
	}
}

func TestHTTPUsageSubmissionReviewAndListing(t *testing.T) {
	f, server := newHTTPFixture(t)
	client := server.Client()
	consumerToken, _ := loginHTTP(t, client, server.URL, "consumer@example.test", "consumer-password")
	stewardToken, _ := loginHTTP(t, client, server.URL, "steward@example.test", "correct-horse-battery")
	dataset := testsupport.PublishedDataset(t, f)
	access := testsupport.AccessRequest(t, f, dataset, 20, "http-usage-grant")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, access.ID, access.Version, "http-usage-approve")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	resp, body := requestJSON(t, client, http.MethodPost, server.URL+"/v1/usage", consumerToken, map[string]any{"grant_id": approved.Grant.ID, "amount": 6, "period": "2026-08", "purpose": "产业模型训练"}, map[string]string{"X-Request-ID": "http-usage-submit"})
	if resp.StatusCode != http.StatusCreated || body["status"] != "pending" {
		t.Fatalf("submit status=%d body=%v", resp.StatusCode, body)
	}
	usageID := int(body["id"].(float64))
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/usage/"+strconv.Itoa(usageID)+"/review", consumerToken, map[string]any{"accept": true, "note": "consumer cannot review"}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("consumer review status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/usage/"+strconv.Itoa(usageID)+"/review", stewardToken, map[string]any{"accept": true, "note": "核验材料完整"}, map[string]string{"X-Request-ID": "http-usage-review"})
	if resp.StatusCode != http.StatusOK || body["status"] != "accepted" {
		t.Fatalf("review status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodGet, server.URL+"/v1/grants/"+strconv.FormatInt(approved.Grant.ID, 10)+"/usage?limit=10", consumerToken, nil, nil)
	if resp.StatusCode != http.StatusOK || body["total"] != float64(1) {
		t.Fatalf("list status=%d body=%v", resp.StatusCode, body)
	}
	grant, err := f.Store.GetGrant(context.Background(), approved.Grant.ID)
	if err != nil || grant.ConsumedQuota != 6 {
		t.Fatalf("grant=%+v err=%v", grant, err)
	}
}

func TestHTTPInvalidPathAndUnknownFields(t *testing.T) {
	_, server := newHTTPFixture(t)
	client := server.Client()
	token, _ := loginHTTP(t, client, server.URL, "publisher@example.test", "publisher-password")
	resp, body := requestJSON(t, client, http.MethodGet, server.URL+"/v1/datasets/not-a-number", token, nil, nil)
	if resp.StatusCode != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Fatalf("invalid path status=%d body=%v", resp.StatusCode, body)
	}
	resp, body = requestJSON(t, client, http.MethodPost, server.URL+"/v1/datasets", token, map[string]any{"name": "x", "description": "d", "industry": "i", "daily_quota": 1, "unexpected": true}, nil)
	if resp.StatusCode != http.StatusBadRequest || body["code"] != "invalid_request" {
		t.Fatalf("unknown field status=%d body=%v", resp.StatusCode, body)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/auth/login", bytes.NewBufferString(`{"email":"publisher@example.test","password":"publisher-password"} {"extra":true}`))
	if err != nil {
		t.Fatalf("new multiple JSON request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	multipleResp, err := client.Do(req)
	if err != nil {
		t.Fatalf("multiple JSON request: %v", err)
	}
	defer multipleResp.Body.Close()
	if multipleResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("multiple JSON values status=%d", multipleResp.StatusCode)
	}
}
