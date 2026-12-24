package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyCarbonctlsOwnHostsAndPagesAreAnswered(t *testing.T) {
	const site = "print.example.com"
	answer := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNoContent) })
	handler := guarded([]string{site}, answer)
	cases := []struct {
		name, method, host string
		headers            map[string]string
		isAnswered         bool
	}{
		{"a command line on loopback", "POST", "127.0.0.1:9086", nil, true},
		{"localhost", "GET", "localhost:9086", nil, true},
		{"IPv6 loopback", "GET", "[::1]:9086", nil, true},
		{"the page on loopback", "POST", "127.0.0.1:9086", map[string]string{"Origin": "http://127.0.0.1:9086", "Sec-Fetch-Site": "same-origin"}, true},
		{"the gateway through the site", "POST", site, nil, true},
		{"the site's page", "POST", site, map[string]string{"Origin": "https://" + site, "Sec-Fetch-Site": "same-origin"}, true},
		{"the site's page, from a browser without Sec-Fetch", "POST", site, map[string]string{"Origin": "https://" + site}, true},
		{"a link followed from another site", "GET", site, map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},

		{"a foreign host", "GET", "attacker.example:9086", nil, false},
		{"a foreign host that says it is same-origin", "POST", "attacker.example", map[string]string{"Origin": "http://attacker.example", "Sec-Fetch-Site": "same-origin"}, false},
		{"a name under the site's", "GET", "a." + site, nil, false},
		{"no host", "GET", "", nil, false},
		{"a foreign origin writing", "POST", "127.0.0.1:9086", map[string]string{"Origin": "https://attacker.example"}, false},
		{"a foreign origin reading", "GET", "127.0.0.1:9086", map[string]string{"Origin": "https://attacker.example"}, false},
		{"a preflight from a foreign origin", "OPTIONS", site, map[string]string{"Origin": "https://attacker.example"}, false},
		{"an opaque origin", "POST", site, map[string]string{"Origin": "null"}, false},
		{"a sibling site", "POST", site, map[string]string{"Origin": "https://other.example.com", "Sec-Fetch-Site": "same-site"}, false},
		{"a picture on another site", "GET", "127.0.0.1:9086", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"}, false},
		{"a frame on another site", "GET", site, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		{"a form on another site", "POST", site, map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, false},
	}
	for _, test := range cases {
		request := httptest.NewRequest(test.method, "/status", nil)
		request.Host = test.host
		for name, value := range test.headers {
			request.Header.Set(name, value)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		want := http.StatusForbidden
		if test.isAnswered {
			want = http.StatusNoContent
		}
		if recorder.Code != want {
			t.Errorf("%s: %d, want %d", test.name, recorder.Code, want)
		}
	}
}

func TestTheWholeServerIsGuarded(t *testing.T) {
	const site = "print.example.com"
	running := startServer(t, nil, t.TempDir(), site)
	defer running.stop()

	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	for _, path := range []string{"/", "/status", "/openapi.json", "/mcp"} {
		cases := []struct {
			name, host, origin string
			isAnswered         bool
		}{
			{"loopback", "", "", true},
			{"the site", site, "", true},
			{"the site's page", site, "https://" + site, true},
			{"a foreign host", "attacker.example", "", false},
			{"a foreign origin", "", "https://attacker.example", false},
		}
		for _, test := range cases {
			method, body := http.MethodGet, ""
			if path == "/mcp" {
				method, body = http.MethodPost, initialize
			}
			request, err := http.NewRequest(method, running.server+path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Host = test.host
			request.Header.Set("Accept", "application/json, text/event-stream")
			request.Header.Set("Content-Type", "application/json")
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			want := http.StatusForbidden
			if test.isAnswered {
				want = http.StatusOK
			}
			if response.StatusCode != want {
				t.Errorf("%s of %s: %d, want %d", test.name, path, response.StatusCode, want)
			}
		}
	}
}
