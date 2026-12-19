package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sorolens/sorolens/apps/api/internal/store"
)

type freshnessResp struct {
	Contracts []struct {
		ID               string `json:"id"`
		Network          string `json:"network"`
		LastSyncedLedger uint32 `json:"last_synced_ledger"`
		Freshness        *struct {
			Status          string `json:"status"`
			GapLedgers      *int64 `json:"gap_ledgers"`
			ReferenceLedger *int64 `json:"reference_ledger"`
		} `json:"freshness"`
	} `json:"contracts"`
}

func syncAt(t *testing.T, ms *store.MockStore, id string, ledger uint32) {
	t.Helper()
	if err := ms.UpsertSyncState(nil, store.SyncState{ContractID: id, LastLedger: ledger}); err != nil {
		t.Fatalf("upsert sync state: %v", err)
	}
}

func getFreshness(t *testing.T, ms *store.MockStore, query string) (*httptest.ResponseRecorder, freshnessResp) {
	t.Helper()
	srv := newTestHandler(ms, true, true)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/compare"+query, nil))
	var resp freshnessResp
	if w.Code == http.StatusOK {
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return w, resp
}

func i64(v int64) *int64 { return &v }

func assertGap(t *testing.T, name string, got *int64, want *int64) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Fatalf("%s: want null gap, got %d", name, *got)
	case want != nil && got == nil:
		t.Fatalf("%s: want gap %d, got null", name, *want)
	case want != nil && got != nil && *want != *got:
		t.Fatalf("%s: want gap %d, got %d", name, *want, *got)
	}
}

// Acceptance: synced ledgers 120 and 117 return gaps of 0 and 3.
func TestCompareFreshness_GapsFromFreshestContract(t *testing.T) {
	ms := store.NewMockStore()
	a, b := compareID("F1"), compareID("F2")
	seedCompareContract(t, ms, a, "mainnet", 2, 1, 10, 10, nil)
	seedCompareContract(t, ms, b, "mainnet", 2, 1, 10, 10, nil)
	syncAt(t, ms, a, 120)
	syncAt(t, ms, b, 117)

	w, resp := getFreshness(t, ms, "?ids="+a+","+b+"&freshness=true")
	if w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d (%s)", w.Code, w.Body.String())
	}
	if len(resp.Contracts) != 2 {
		t.Fatalf("want 2 entries, got %d", len(resp.Contracts))
	}
	for i, want := range []int64{0, 3} {
		f := resp.Contracts[i].Freshness
		if f == nil {
			t.Fatalf("entry %d: freshness missing", i)
		}
		if f.Status != "known" {
			t.Fatalf("entry %d: want status known, got %q", i, f.Status)
		}
		assertGap(t, "entry", f.GapLedgers, i64(want))
		assertGap(t, "entry reference", f.ReferenceLedger, i64(120))
	}
	if resp.Contracts[0].LastSyncedLedger != 120 || resp.Contracts[1].LastSyncedLedger != 117 {
		t.Fatalf("unexpected synced ledgers: %+v", resp.Contracts)
	}
}

// Opt-in: without ?freshness=true the response shape is unchanged.
func TestCompareFreshness_OmittedUnlessRequested(t *testing.T) {
	ms := store.NewMockStore()
	a := compareID("F1")
	seedCompareContract(t, ms, a, "mainnet", 1, 1, 10, 10, nil)
	syncAt(t, ms, a, 120)

	for _, q := range []string{"?ids=" + a, "?ids=" + a + "&freshness=false"} {
		w, resp := getFreshness(t, ms, q)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: want 200, got %d", q, w.Code)
		}
		if resp.Contracts[0].Freshness != nil {
			t.Fatalf("%s: freshness must be omitted when not requested", q)
		}
	}

	w, _ := getFreshness(t, ms, "?ids="+a+"&freshness=maybe")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid freshness: want 422, got %d (%s)", w.Code, w.Body.String())
	}
}

// Absent sync data stays unknown and never becomes the reference, even
// though its last_synced_ledger reads 0.
func TestCompareFreshness_AbsentSyncPointIsUnknown(t *testing.T) {
	ms := store.NewMockStore()
	a, b, missing := compareID("F1"), compareID("F2"), compareID("F3")
	seedCompareContract(t, ms, a, "mainnet", 2, 1, 10, 10, nil)
	seedCompareContract(t, ms, b, "mainnet", 2, 1, 10, 10, nil)
	syncAt(t, ms, a, 120)
	syncAt(t, ms, b, 117)
	// "missing" is not registered at all.

	_, resp := getFreshness(t, ms, "?ids="+a+","+b+","+missing+"&freshness=true")
	if len(resp.Contracts) != 3 {
		t.Fatalf("want 3 entries, got %d", len(resp.Contracts))
	}
	assertGap(t, "a", resp.Contracts[0].Freshness.GapLedgers, i64(0))
	assertGap(t, "b", resp.Contracts[1].Freshness.GapLedgers, i64(3))
	m := resp.Contracts[2].Freshness
	if m == nil || m.Status != "unknown" {
		t.Fatalf("absent contract: want status unknown, got %+v", m)
	}
	assertGap(t, "absent", m.GapLedgers, nil)
	// Untracked contracts have no network, so they are not attached to any
	// network's reference ledger either.
	assertGap(t, "absent reference", m.ReferenceLedger, nil)

	// A registered contract that has never synced is unknown too.
	c := compareID("F4")
	seedCompareContract(t, ms, c, "mainnet", 1, 0, 10, 10, nil)
	_, resp = getFreshness(t, ms, "?ids="+a+","+c+"&freshness=true")
	if f := resp.Contracts[1].Freshness; f == nil || f.Status != "unknown" || f.GapLedgers != nil {
		t.Fatalf("never-synced contract: want unknown with null gap, got %+v", f)
	}
	assertGap(t, "a stays freshest", resp.Contracts[0].Freshness.GapLedgers, i64(0))
}

// Contracts on different networks are never compared with each other.
func TestCompareFreshness_NoComparisonAcrossNetworks(t *testing.T) {
	ms := store.NewMockStore()
	a, b, tn := compareID("F1"), compareID("F2"), compareID("T1")
	seedCompareContract(t, ms, a, "mainnet", 2, 1, 10, 10, nil)
	seedCompareContract(t, ms, b, "mainnet", 2, 1, 10, 10, nil)
	seedCompareContract(t, ms, tn, "testnet", 2, 1, 10, 10, nil)
	syncAt(t, ms, a, 120)
	syncAt(t, ms, b, 117)
	syncAt(t, ms, tn, 5000)

	_, resp := getFreshness(t, ms, "?ids="+a+","+b+","+tn+"&freshness=true")
	assertGap(t, "mainnet a", resp.Contracts[0].Freshness.GapLedgers, i64(0))
	assertGap(t, "mainnet b", resp.Contracts[1].Freshness.GapLedgers, i64(3))
	assertGap(t, "mainnet ref", resp.Contracts[1].Freshness.ReferenceLedger, i64(120))
	assertGap(t, "testnet", resp.Contracts[2].Freshness.GapLedgers, i64(0))
	assertGap(t, "testnet ref", resp.Contracts[2].Freshness.ReferenceLedger, i64(5000))
}
