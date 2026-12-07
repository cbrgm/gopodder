package gopodder

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// syncLogin logs a sync login in over the gPodder API and returns its session cookie.
func syncLogin(t *testing.T, handler http.Handler, username, password string) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/2/auth/"+username+"/login.json", nil)
	r.SetBasicAuth(username, password)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	idx := slices.IndexFunc(cookies, func(c *http.Cookie) bool { return c.Name == "sessionid" && c.Value != "" })
	if w.Code != http.StatusOK || idx == -1 {
		t.Fatalf("login failed: status = %d, cookies = %v", w.Code, cookies)
	}
	return cookies[idx]
}

// syncStatus is the status of a cookie-only gPodder API request.
func syncStatus(handler http.Handler, username string, session *http.Cookie) int {
	r := httptest.NewRequest(http.MethodGet, "/api/2/devices/"+username+".json", nil)
	r.AddCookie(session)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code
}

// postFormAs posts a web UI form as the given session.
func postFormAs(handler http.Handler, path, webSession, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(withCSRF(webSession, body)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "web_session", Value: webSession})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

// webStatus is the status of a web UI page request made with the given session.
func webStatus(handler http.Handler, webSession string) int {
	r := httptest.NewRequest(http.MethodGet, "/users", nil)
	r.AddCookie(&http.Cookie{Name: "web_session", Value: webSession})
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code
}

func TestSyncLogin_OneSessionPerDevice(t *testing.T) {
	store := newFixtureStore(t)
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass")})
	handler := newTestAPI(store).Handler()

	phone := syncLogin(t, handler, "testuser", "testpass")
	laptop := syncLogin(t, handler, "testuser", "testpass")

	if got := syncStatus(handler, "testuser", phone); got != http.StatusOK {
		t.Errorf("first session after a second login: status = %d, want 200", got)
	}
	if got := syncStatus(handler, "testuser", laptop); got != http.StatusOK {
		t.Errorf("second session: status = %d, want 200", got)
	}

	r := httptest.NewRequest(http.MethodPost, "/api/2/auth/testuser/logout.json", nil)
	r.AddCookie(laptop)
	handler.ServeHTTP(httptest.NewRecorder(), r)

	if got := syncStatus(handler, "testuser", laptop); got != http.StatusUnauthorized {
		t.Errorf("logged out session: status = %d, want 401", got)
	}
	if got := syncStatus(handler, "testuser", phone); got != http.StatusOK {
		t.Errorf("other session after a logout: status = %d, want 200", got)
	}
}

func TestSyncLoginPasswordChange_EndsSessions(t *testing.T) {
	store := newFixtureStore(t)
	sid := "user-session"
	addAccount(t, store, Account{ID: "u1", Username: "acct1", PWHash: testHash("pass"), Role: RoleStandard, SessionID: &sid})
	addUser(t, store, User{Username: "testuser", PWHash: testHash("testpass"), AccountID: "u1"})
	handler := newTestAPI(store).Handler()

	phone := syncLogin(t, handler, "testuser", "testpass")
	laptop := syncLogin(t, handler, "testuser", "testpass")

	w := postFormAs(handler, "/users/testuser/password", sid, "password=newpass123&password2=newpass123")
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "flash=") {
		t.Fatalf("password change failed, redirect = %q", loc)
	}

	for name, c := range map[string]*http.Cookie{"phone": phone, "laptop": laptop} {
		if got := syncStatus(handler, "testuser", c); got != http.StatusUnauthorized {
			t.Errorf("%s session after password change: status = %d, want 401", name, got)
		}
	}
}

func TestAccountPasswordChange_RotatesWebSession(t *testing.T) {
	store := newFixtureStore(t)
	sid := "user-session"
	addAccount(t, store, Account{ID: "u1", Username: "acct1", PWHash: testHash("oldpass1"), Role: RoleStandard, SessionID: &sid})
	handler := newTestAPI(store).Handler()

	w := postFormAs(handler, "/account/password", sid, "current_password=oldpass1&password=newpass123&password2=newpass123")
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "flash=") {
		t.Fatalf("password change failed, redirect = %q", loc)
	}

	if got := webStatus(handler, sid); got != http.StatusSeeOther {
		t.Errorf("old session after password change: status = %d, want redirect to login", got)
	}

	cookies := w.Result().Cookies()
	idx := slices.IndexFunc(cookies, func(c *http.Cookie) bool { return c.Name == "web_session" && c.Value != "" })
	if idx == -1 {
		t.Fatal("expected a fresh web_session cookie, the user changing the password stays logged in")
	}
	if cookies[idx].Value == sid {
		t.Error("session ID was not rotated")
	}
	if got := webStatus(handler, cookies[idx].Value); got != http.StatusOK {
		t.Errorf("new session: status = %d, want 200", got)
	}
}

func TestAdminPasswordReset_EndsAccountSession(t *testing.T) {
	store := newFixtureStore(t)
	adminSID, userSID := "admin-session", "user-session"
	must(t, store.UpdateAccountSession(t.Context(), "admin-id", &adminSID, time.Now()))
	addAccount(t, store, Account{ID: "u1", Username: "acct1", PWHash: testHash("pass"), Role: RoleStandard, SessionID: &userSID})
	handler := newTestAPI(store).Handler()

	w := postFormAs(handler, "/admin/accounts/u1/password", adminSID, "password=newpass123&password2=newpass123")
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "flash=") {
		t.Fatalf("password reset failed, redirect = %q", loc)
	}

	if got := webStatus(handler, userSID); got != http.StatusSeeOther {
		t.Errorf("account session after admin reset: status = %d, want redirect to login", got)
	}
	if got := webStatus(handler, adminSID); got != http.StatusOK {
		t.Errorf("admin session after resetting another account: status = %d, want 200", got)
	}
}
