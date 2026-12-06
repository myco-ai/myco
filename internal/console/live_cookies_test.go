package console

import (
	"net/http"
	"net/url"
	"testing"
)

func TestLiveCookieSessionsIsolatePagesAndCredentialChanges(t *testing.T) {
	first, second := &liveCookieSessions{}, &liveCookieSessions{}
	target, _ := url.Parse("http://localhost/")
	jar := first.forToken("viewer-one")
	jar.SetCookies(target, []*http.Cookie{{Name: "session", Value: "private", Path: "/", HttpOnly: true}})
	if len(first.forToken("viewer-one").Cookies(target)) != 1 {
		t.Fatal("page reload lost session")
	}
	if len(second.forToken("viewer-one").Cookies(target)) != 0 {
		t.Fatal("another page inherited session")
	}
	if len(first.forToken("viewer-two").Cookies(target)) != 0 {
		t.Fatal("another viewer inherited session")
	}
	// An in-flight response from the previous viewer holds only its old jar.
	jar.SetCookies(target, []*http.Cookie{{Name: "late", Value: "old", Path: "/"}})
	if len(first.forToken("viewer-two").Cookies(target)) != 0 {
		t.Fatal("late response crossed viewer identities")
	}
	if len(first.forToken("viewer-one").Cookies(target)) != 0 {
		t.Fatal("signing back in restored a previous identity's session")
	}
}
