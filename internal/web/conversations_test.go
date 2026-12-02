package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/buraksocial/IgnisForum/internal/auth"
)

func TestConversationBlockingAndDrafts(t *testing.T) {
	ts, s, _, authSvc, _ := newTestServerWithDeps(t, Deps{PreviewLocale: "en"})
	a := register(t, ts, "draftauthor")
	b := register(t, ts, "draftpeer")
	users := auth.NewUserRepo(authSvc, auth.NewRateLimiter(s))
	peer, _ := users.ByName("draftpeer")
	profile := "/members/" + itoa(peer.ID)
	compose := "/conversations/new"
	post := func(client *http.Client, page, endpoint string, form url.Values, status int) string {
		t.Helper()
		form.Set("csrf", mustFindCSRF(t, client, ts.URL+page))
		res := formPost(t, client, ts.URL+endpoint, form)
		if res.StatusCode != status {
			t.Fatalf("POST %s: %d, want %d", endpoint, res.StatusCode, status)
		}
		return res.Header.Get("Location")
	}
	assertContent := func(client *http.Client, path, text string, want bool) {
		t.Helper()
		status, body, _ := getBody(t, client, ts.URL+path)
		if status != 200 || strings.Contains(body, text) != want {
			t.Fatalf("GET %s: %d, presence of %q should be %t", path, status, text, want)
		}
	}
	newMessage := func(recipient, action string) url.Values {
		return url.Values{"recipient": {recipient}, "action": {action}, "subject": {"Private subject"}, "body": {"composed privately"}}
	}
	post(a, compose, compose, newMessage("draftpeer", "save_draft"), 303)
	assertContent(a, compose, "composed privately", true)
	assertContent(b, compose, "composed privately", false)
	assertContent(b, "/conversations", "Private subject", false)
	path := post(a, compose, compose, newMessage("draftpeer", "send"), 303)
	assertContent(a, compose, "composed privately", false)
	post(a, path, path+"/reply", url.Values{"action": {"save_draft"}, "body": {"owner-only reply"}}, 303)
	assertContent(a, path, "owner-only reply", true)
	assertContent(b, path, "owner-only reply", false)
	bad := formPost(t, a, ts.URL+profile+"/message-block", url.Values{"action": {"block"}})
	if bad.StatusCode != 403 {
		t.Fatalf("block without CSRF: %d", bad.StatusCode)
	}
	post(a, profile, profile+"/message-block", url.Values{"action": {"block"}}, 303)
	post(b, path, path+"/reply", url.Values{"body": {"blocked reply"}}, 403)
	post(a, path, path+"/reply", url.Values{"body": {"blocked reply"}}, 403)
	post(b, compose, compose, newMessage("draftauthor", "send"), 400)
	post(a, compose, compose, newMessage("draftpeer", "send"), 400)
	assertContent(a, path, "owner-only reply", true)
	assertContent(b, path, "composed privately", true)
	assertContent(b, path, "blocked reply", false)
	post(a, profile, profile+"/message-block", url.Values{"action": {"unblock"}}, 303)
	post(a, path, path+"/reply", url.Values{"action": {"discard_draft"}}, 303)
	assertContent(a, path, "owner-only reply", false)
	post(b, path, path+"/reply", url.Values{"body": {"unblocked reply"}}, 303)
	assertContent(a, path, "unblocked reply", true)
}

func TestRevokeAllSessionsRoutePreservesCurrentSession(t *testing.T) {
	ts, s, _, authSvc, _ := newTestServerWithDeps(t, Deps{PreviewLocale: "en"})
	client := register(t, ts, "session_revoke_all")
	users := auth.NewUserRepo(authSvc, auth.NewRateLimiter(s))
	user, ok := users.ByName("session_revoke_all")
	if !ok {
		t.Fatal("registered user not found")
	}
	other, err := authSvc.CreateSession(user.ID, true, "198.51.100.22")
	if err != nil {
		t.Fatal(err)
	}
	page := ts.URL + "/account/sessions"
	csrf := mustFindCSRF(t, client, page)
	resp := formPost(t, client, ts.URL+"/account/sessions/revoke-all", url.Values{"csrf": {csrf}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("revoke-all status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	if authSvc.GetSession(other.SID) != nil {
		t.Fatal("other session remains active")
	}
	code, body, _ := getBody(t, client, page)
	if code != http.StatusOK || !strings.Contains(body, "This device") {
		t.Fatalf("current session was not retained: status=%d", code)
	}
}

func TestConversationPagesAndUnreadNotification(t *testing.T) {
	ts, s, repos, authSvc, _ := newTestServerWithDeps(t, Deps{PreviewLocale: "en"})
	sender := register(t, ts, "pm_sender")
	recipient := register(t, ts, "pm_recipient")
	outsider := register(t, ts, "pm_outsider")
	formURL := ts.URL + "/conversations/new"
	res := formPost(t, sender, formURL, url.Values{
		"csrf": {mustFindCSRF(t, sender, formURL)}, "recipient": {"pm_recipient"},
		"subject": {"Private subject"}, "body": {"first private message"},
	})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("create status = %d", res.StatusCode)
	}
	path := res.Header.Get("Location")
	users := auth.NewUserRepo(authSvc, auth.NewRateLimiter(s))
	a, _ := users.ByName("pm_sender")
	b, _ := users.ByName("pm_recipient")
	id := parseID(strings.TrimPrefix(path, "/conversations/"))
	for i := 0; i < pageSize; i++ {
		if _, err := repos.Conversations.Reply(a.ID, id, "newer message"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < pageSize; i++ {
		if _, err := repos.Conversations.Create(a.ID, b.ID, "Newer subject", "another conversation"); err != nil {
			t.Fatal(err)
		}
	}
	assertPage := func(client *http.Client, path string, status int, want, absent string) {
		t.Helper()
		code, body, _ := getBody(t, client, ts.URL+path)
		if code != status || (want != "" && !strings.Contains(body, want)) || (absent != "" && strings.Contains(body, absent)) {
			t.Fatalf("GET %s: status=%d; want %q present and %q absent", path, code, want, absent)
		}
	}
	assertPage(outsider, path, 404, "", "Private subject")
	assertPage(outsider, "/notifications", 200, "", "unread private conversation")
	assertPage(recipient, "/conversations", 200, `?p=2`, "Private subject")
	assertPage(recipient, "/conversations?p=2", 200, "Private subject", "Newer subject")
	assertPage(recipient, path+"?p=2", 200, "first private message", "newer message")
	assertPage(recipient, "/notifications", 200, "21 unread private conversations", "Private subject")
	assertPage(recipient, path, 200, "newer message", "first private message")
	assertPage(recipient, "/notifications", 200, "20 unread private conversations", "Private subject")
}
