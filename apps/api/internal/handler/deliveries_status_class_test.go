package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sorolens/sorolens/apps/api/internal/store"
)

type deliveryListResp struct {
	Deliveries []struct {
		ID             string `json:"id"`
		ResponseStatus *int   `json:"response_status"`
	} `json:"deliveries"`
	NextCursor string `json:"next_cursor"`
}

func intp(v int) *int { return &v }

// seedDeliveryLog creates a subscription with an interleaved log of 204, 404,
// 503 and transport-failure (no response) attempts, newest first:
// d01 204, d02 503, d03 none, d04 404, d05 204, d06 none, d07 503, d08 404,
// d09 200, d10 none.
func seedDeliveryLog(t *testing.T) *store.MockStore {
	t.Helper()
	ms := seedRBACUsers(t)
	seedMonitored(t, ms)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := ms.Create(ctx, store.AlertSubscription{ID: "sub_log", ContractID: "C1", WebhookURL: "https://example.com/h", ChannelType: "webhook", SeverityFilter: "Critical", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	statuses := []*int{intp(204), intp(503), nil, intp(404), intp(204), nil, intp(503), intp(404), intp(200), nil}
	for i, st := range statuses {
		d := store.WebhookDelivery{
			ID:             "d" + string(rune('0'+(i+1)/10)) + string(rune('0'+(i+1)%10)),
			SubscriptionID: "sub_log",
			AttemptNumber:  1,
			Status:         "delivered",
			ResponseStatus: st,
			CreatedAt:      now.Add(-time.Duration(i) * time.Minute),
			UpdatedAt:      now,
		}
		if err := ms.UpsertDelivery(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	return ms
}

func listDeliveries(t *testing.T, ms *store.MockStore, query string) (int, deliveryListResp, string) {
	t.Helper()
	srv := newTestHandler(ms, true, true)
	w := doRequestAsUser(srv, http.MethodGet, "/api/v1/watchdog/subscriptions/sub_log/deliveries"+query, adminToken, contributorUser, "")
	var resp deliveryListResp
	if w.Code == http.StatusOK {
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return w.Code, resp, w.Body.String()
}

func ids(resp deliveryListResp) string {
	out := make([]string, len(resp.Deliveries))
	for i, d := range resp.Deliveries {
		out[i] = d.ID
	}
	return strings.Join(out, ",")
}

// Acceptance: fixtures distinguish 204, 404, 503 and transport failures.
func TestListDeliveriesStatusClassFilter(t *testing.T) {
	ms := seedDeliveryLog(t)
	cases := []struct {
		query string
		want  string
	}{
		{"", "d01,d02,d03,d04,d05,d06,d07,d08,d09,d10"},
		{"?status_class=2xx", "d01,d05,d09"},
		{"?status_class=4xx", "d04,d08"},
		{"?status_class=5xx", "d02,d07"},
		{"?status_class=none", "d03,d06,d10"},
		{"?status_class=3xx", ""},
		{"?status_class=5XX", "d02,d07"},
	}
	for _, tc := range cases {
		code, resp, body := listDeliveries(t, ms, tc.query)
		if code != http.StatusOK {
			t.Fatalf("%q: want 200, got %d (%s)", tc.query, code, body)
		}
		if got := ids(resp); got != tc.want {
			t.Fatalf("%q: want [%s], got [%s]", tc.query, tc.want, got)
		}
	}
}

// The filter is applied before pagination: a page of 2 filtered rows is full
// even though other classes sit between them, and the cursor continues
// within the filtered set.
func TestListDeliveriesStatusClassFilterBeforePagination(t *testing.T) {
	ms := seedDeliveryLog(t)
	code, page1, body := listDeliveries(t, ms, "?status_class=none&limit=2")
	if code != http.StatusOK {
		t.Fatalf("want 200, got %d (%s)", code, body)
	}
	if got := ids(page1); got != "d03,d06" {
		t.Fatalf("page 1: want [d03,d06], got [%s]", got)
	}
	if page1.NextCursor == "" {
		t.Fatal("page 1: expected a next cursor")
	}
	code, page2, body := listDeliveries(t, ms, "?status_class=none&limit=2&cursor="+page1.NextCursor)
	if code != http.StatusOK {
		t.Fatalf("page 2: want 200, got %d (%s)", code, body)
	}
	if got := ids(page2); got != "d10" {
		t.Fatalf("page 2: want [d10], got [%s]", got)
	}
	if page2.NextCursor != "" {
		t.Fatalf("page 2: want empty next cursor, got %q", page2.NextCursor)
	}
}

// Acceptance: an unsupported class returns a useful validation response.
func TestListDeliveriesUnsupportedStatusClass(t *testing.T) {
	ms := seedDeliveryLog(t)
	for _, bad := range []string{"6xx", "500", "failed", "2x"} {
		code, _, body := listDeliveries(t, ms, "?status_class="+bad)
		if code != http.StatusUnprocessableEntity {
			t.Fatalf("%q: want 422, got %d (%s)", bad, code, body)
		}
		if !strings.Contains(body, "status_class must be one of 2xx, 3xx, 4xx, 5xx, or none") {
			t.Fatalf("%q: validation message not useful: %s", bad, body)
		}
	}
}

func TestDeliveryMatchesStatusClass(t *testing.T) {
	cases := []struct {
		status *int
		class  string
		want   bool
	}{
		{intp(204), "2xx", true},
		{intp(200), "2xx", true},
		{intp(404), "4xx", true},
		{intp(404), "5xx", false},
		{intp(503), "5xx", true},
		{intp(301), "3xx", true},
		{nil, "none", true},
		{nil, "5xx", false},
		{intp(503), "none", false},
		{nil, "", true},
	}
	for _, tc := range cases {
		if got := store.DeliveryMatchesStatusClass(tc.status, tc.class); got != tc.want {
			t.Errorf("status=%v class=%q: want %v, got %v", tc.status, tc.class, tc.want, got)
		}
	}
}
