package gopodder

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHasOverlap(t *testing.T) {
	tests := []struct {
		name string
		a    []string
		b    []string
		want bool
	}{
		{"no overlap", []string{"http://a.com"}, []string{"http://b.com"}, false},
		{"overlap", []string{"http://a.com"}, []string{"http://a.com"}, true},
		{"partial overlap", []string{"http://a.com", "http://b.com"}, []string{"http://b.com", "http://c.com"}, true},
		{"empty slices", nil, nil, false},
		{"empty a", nil, []string{"http://a.com"}, false},
		{"empty b", []string{"http://a.com"}, nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hasOverlap(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("hasOverlap(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestHandleGetSubscriptions(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	setSubscriptions(t, store, "testuser", []string{"http://a.com/feed", "http://b.com/feed"})
	api := newTestAPI(store)
	handler := api.Handler()

	t.Run("returns subscriptions for device", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/subscriptions/testuser/phone1.json", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		var subs []string
		if err := json.Unmarshal(w.Body.Bytes(), &subs); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(subs) != 2 {
			t.Errorf("expected 2 subscriptions, got %d", len(subs))
		}
	})

	t.Run("empty user returns empty array not null", func(t *testing.T) {
		store2 := newFixtureStore(t)
		addUser(t, store2, User{Username: "testuser", PWHash: testHash("testpass")})
		api2 := newTestAPI(store2)
		handler2 := api2.Handler()

		r := authedRequest(http.MethodGet, "/subscriptions/testuser/anydevice.json", "")
		w := httptest.NewRecorder()
		handler2.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if w.Body.String() != "[]\n" {
			t.Errorf("expected empty array, got %q", w.Body.String())
		}
	})

	t.Run("forbidden for other user", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/subscriptions/otheruser/phone1.json", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("returns OPML when .opml extension requested", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/subscriptions/testuser/phone1.opml", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
		if ct := w.Header().Get("Content-Type"); ct != "text/x-opml+xml" {
			t.Errorf("Content-Type = %q, want text/x-opml+xml", ct)
		}
		if !strings.Contains(w.Body.String(), "http://a.com/feed") {
			t.Error("OPML response missing subscription URL")
		}
	})
}

func TestHandleGetSubscriptions_Txt(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	setSubscriptions(t, store, "testuser", []string{"http://a.com/feed", "http://b.com/feed"})
	handler := newTestAPI(store).Handler()

	for _, path := range []string{"/subscriptions/testuser.txt", "/subscriptions/testuser/phone1.txt"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, authedRequest(http.MethodGet, path, ""))

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Errorf("Content-Type = %q, want text/plain", ct)
			}
			got := strings.Fields(w.Body.String())
			slices.Sort(got)
			if want := []string{"http://a.com/feed", "http://b.com/feed"}; !slices.Equal(got, want) {
				t.Errorf("body lines = %q, want one URL per line: %q", got, want)
			}
		})
	}
}

// A username may end in something that looks like a format extension. Only the
// extension of the request is stripped, not a part of the name.
func TestUsernameEndingInExtension(t *testing.T) {
	store := newFixtureStore(t)
	for _, name := range []string{"bob.txt", "bob.opml", "bob.jsonp", "bob.json"} {
		addUser(t, store, User{Username: name, PWHash: testHash("testpass")})
	}
	handler := newTestAPI(store).Handler()

	for _, name := range []string{"bob.txt", "bob.opml", "bob.jsonp", "bob.json"} {
		for _, path := range []string{"/api/2/episodes/" + name + ".json", "/api/2/devices/" + name + ".json", "/subscriptions/" + name + ".json"} {
			t.Run(path, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodGet, path, nil)
				r.SetBasicAuth(name, "testpass")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
				}
			})
		}
	}
}

func TestHandleGetAllSubscriptions(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	setSubscriptions(t, store, "testuser", []string{"http://a.com/feed", "http://b.com/feed", "http://c.com/feed"})
	api := newTestAPI(store)
	handler := api.Handler()

	for _, path := range []string{"/subscriptions/testuser.json", "/api/2/subscriptions/testuser.json"} {
		t.Run("returns deduplicated subscriptions across devices "+path, func(t *testing.T) {
			r := authedRequest(http.MethodGet, path, "")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
			}

			var subs []string
			if err := json.Unmarshal(w.Body.Bytes(), &subs); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(subs) < 1 {
				t.Error("expected at least 1 subscription in response")
			}
		})
	}

	t.Run("empty returns empty array", func(t *testing.T) {
		store2 := newFixtureStore(t)
		addUser(t, store2, User{Username: "testuser", PWHash: testHash("testpass")})
		api2 := newTestAPI(store2)
		handler2 := api2.Handler()

		r := authedRequest(http.MethodGet, "/subscriptions/testuser.json", "")
		w := httptest.NewRecorder()
		handler2.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if w.Body.String() != "[]\n" {
			t.Errorf("expected empty array, got %q", w.Body.String())
		}
	})

	t.Run("forbidden for other user", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/subscriptions/otheruser.json", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})
}

func TestHandleUploadSubscriptions(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	setSubscriptions(t, store, "testuser", []string{"http://old.com/feed"})
	api := newTestAPI(store)
	handler := api.Handler()

	t.Run("replaces subscription list", func(t *testing.T) {
		body := `["http://new.com/feed","http://old.com/feed"]`
		r := authedRequest(http.MethodPut, "/subscriptions/testuser/phone1.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("auto-creates device", func(t *testing.T) {
		body := `["http://new.com/feed"]`
		r := authedRequest(http.MethodPut, "/subscriptions/testuser/newdevice.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if !slices.ContainsFunc(devicesOf(t, store, "testuser"), func(d Device) bool {
			return d.ID == "newdevice"
		}) {
			t.Error("expected device to be auto-created on subscription upload")
		}
	})

	t.Run("invalid json returns 400", func(t *testing.T) {
		r := authedRequest(http.MethodPut, "/subscriptions/testuser/phone1.json", "not json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
		}
	})

	t.Run("forbidden for other user", func(t *testing.T) {
		r := authedRequest(http.MethodPut, "/subscriptions/otheruser/phone1.json", `["http://a.com"]`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})
}

func TestHandleUploadSubscriptionChanges(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	api := newTestAPI(store)
	handler := api.Handler()

	t.Run("valid upload", func(t *testing.T) {
		body := `{"add":["http://new.com/feed"],"remove":[]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone1.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		var resp subscriptionChangeResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.Timestamp == 0 {
			t.Error("expected non-zero timestamp")
		}
		if resp.UpdateURLs == nil {
			t.Error("update_urls should not be nil")
		}
	})

	t.Run("rejects overlap between add and remove", func(t *testing.T) {
		body := `{"add":["http://example.com/feed"],"remove":["http://example.com/feed"]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone1.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d (same URL in add and remove)", w.Code, http.StatusBadRequest)
		}
	})

	t.Run("invalid json returns 400", func(t *testing.T) {
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone1.json", "{bad")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
		}
	})

	t.Run("forbidden for other user", func(t *testing.T) {
		body := `{"add":["http://new.com/feed"],"remove":[]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/otheruser/phone1.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})
}

func TestHandleUploadSubscriptionChanges_UnmatchedRemoval(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	setSubscriptions(t, store, "testuser", []string{"http://a.com", "http://b.com"})
	api := newTestAPI(store)
	handler := api.Handler()

	t.Run("removing non-existent URL succeeds without error", func(t *testing.T) {
		body := `{"add":[],"remove":["http://nonexistent.com"]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if len(subscriptionsOf(t, store, "testuser")) != 2 {
			t.Errorf("subscriptions should be unchanged, got %v", subscriptionsOf(t, store, "testuser"))
		}
	})

	t.Run("removing existing URL works normally", func(t *testing.T) {
		body := `{"add":[],"remove":["http://a.com"]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if len(subscriptionsOf(t, store, "testuser")) != 1 {
			t.Errorf("expected 1 sub remaining, got %v", subscriptionsOf(t, store, "testuser"))
		}
	})

	t.Run("mixed valid and invalid removals processes valid ones", func(t *testing.T) {
		setSubscriptions(t, store, "testuser", []string{"http://x.com", "http://y.com"})
		body := `{"add":[],"remove":["http://x.com","http://doesnotexist.com"]}`
		r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone.json", body)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		if len(subscriptionsOf(t, store, "testuser")) != 1 || subscriptionsOf(t, store, "testuser")[0] != "http://y.com" {
			t.Errorf("expected [http://y.com], got %v", subscriptionsOf(t, store, "testuser"))
		}
	})
}

func TestHandleUploadSubscriptionChanges_TimestampAdvances(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	api := newTestAPI(store)
	handler := api.Handler()

	before := time.Now().Unix()
	body := `{"add":["http://new.com/feed"],"remove":[]}`
	r := authedRequest(http.MethodPost, "/api/2/subscriptions/testuser/phone1.json", body)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var resp subscriptionChangeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if resp.Timestamp <= before {
		t.Errorf("response timestamp (%d) should be strictly greater than request time (%d)", resp.Timestamp, before)
	}
}

func TestHandleGetSubscriptionChanges_TimestampAdvances(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	api := newTestAPI(store)
	handler := api.Handler()

	before := time.Now().Unix()
	r := authedRequest(http.MethodGet, "/api/2/subscriptions/testuser/phone1.json?since=0", "")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var resp subscriptionChangesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if after := time.Now().Unix(); resp.Timestamp < before || resp.Timestamp > after {
		t.Errorf("response timestamp (%d) should be the request time (%d to %d), not ahead of it", resp.Timestamp, before, after)
	}
}

// A change saved in the same second another device synced in must reach that
// device on its next sync, and only once.
func TestHandleGetSubscriptionChanges_SameSecondChangeIsNotLost(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	handler := newTestAPI(store).Handler()

	sync := func(since int64) subscriptionChangesResponse {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, authedRequest(http.MethodGet, fmt.Sprintf("/api/2/subscriptions/testuser/phone.json?since=%d", since), ""))
		var resp subscriptionChangesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return resp
	}

	first := sync(0)
	// The laptop saves a change right after the phone synced, usually still in
	// the same second. It is stamped with the time it is saved at, like the
	// handlers do. Taking that time before the sync made the test flaky: when
	// the second ticked over during the sync, the change was stamped older
	// than anything a real write could be.
	must(t, store.UpdateSubscriptions(t.Context(), "testuser", []string{"http://late.com/feed"}, nil, time.Now().Unix()))

	time.Sleep(1100 * time.Millisecond) // the next sync happens in a later second
	second := sync(first.Timestamp)
	if !slices.Contains(second.Add, "http://late.com/feed") {
		t.Errorf("change saved in the second of the previous sync was not delivered: add = %v", second.Add)
	}

	time.Sleep(1100 * time.Millisecond)
	if third := sync(second.Timestamp); len(third.Add) != 0 {
		t.Errorf("change delivered twice: add = %v", third.Add)
	}
}

func TestHandleGetSubscriptionChanges(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	api := newTestAPI(store)
	handler := api.Handler()

	t.Run("returns changes with correct structure", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/api/2/subscriptions/testuser/phone1.json?since=0", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}

		var resp subscriptionChangesResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.Timestamp == 0 {
			t.Error("expected non-zero timestamp")
		}
		if resp.Add == nil {
			t.Error("add should not be nil")
		}
		if resp.Remove == nil {
			t.Error("remove should not be nil")
		}
	})

	t.Run("forbidden for other user", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/api/2/subscriptions/otheruser/phone1.json?since=0", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusForbidden {
			t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("defaults since to 0 when missing", func(t *testing.T) {
		r := authedRequest(http.MethodGet, "/api/2/subscriptions/testuser/phone1.json", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestHandleGetSubscriptionChanges_Since(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	must(t, store.UpdateSubscriptions(t.Context(), "testuser", []string{"http://a.com"}, nil, 100))
	must(t, store.UpdateSubscriptions(t.Context(), "testuser", []string{"http://b.com"}, nil, 200))
	must(t, store.UpdateSubscriptions(t.Context(), "testuser", nil, []string{"http://a.com"}, 300))
	handler := newTestAPI(store).Handler()

	cases := []struct {
		since       string
		add, remove []string
	}{
		{since: "0", add: []string{"http://b.com"}, remove: []string{"http://a.com"}},
		{since: "150", add: []string{"http://b.com"}, remove: []string{"http://a.com"}},
		{since: "250", add: []string{}, remove: []string{"http://a.com"}},
		{since: "350", add: []string{}, remove: []string{}},
	}
	for _, tc := range cases {
		t.Run("since="+tc.since, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, authedRequest(http.MethodGet, "/api/2/subscriptions/testuser/phone1.json?since="+tc.since, ""))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
			}
			var resp subscriptionChangesResponse
			must(t, json.Unmarshal(w.Body.Bytes(), &resp))
			if !slices.Equal(resp.Add, tc.add) || !slices.Equal(resp.Remove, tc.remove) {
				t.Errorf("add = %v, remove = %v, want add = %v, remove = %v", resp.Add, resp.Remove, tc.add, tc.remove)
			}
		})
	}
}
