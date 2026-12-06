package api

// LiveCookieHeader and LiveSetCookieHeader carry base64-encoded application
// cookie headers between the App and an authenticated live-page endpoint.
// They must never reach the browser or the forwarded application's server.
const (
	LiveCookieHeader    = "X-Myco-Live-Cookie"
	LiveSetCookieHeader = "X-Myco-Live-Set-Cookie"
)
