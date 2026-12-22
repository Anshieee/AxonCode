package web

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDashboardCookieAcrossRelisten(t *testing.T) {
	s := NewServer(NewHub("mock", "", "", "zh"))
	defer s.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	var previous string
	for range 2 {
		login, err := s.Relisten("127.0.0.1", 0)
		if err != nil {
			t.Fatal(err)
		}
		base, _, _ := strings.Cut(login, "/?")
		if previous == "" {
			resp, err := client.Get(login)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			cookies := resp.Cookies()
			if resp.StatusCode != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
				t.Fatal("expected a successful login with a strict HttpOnly cookie")
			}
		}
		for _, path := range []string{"/", "/api/events"} {
			resp, err := client.Get(base + path)
			if err != nil {
				t.Fatal(err)
			}
			if path == "/api/events" {
				line, err := bufio.NewReader(resp.Body).ReadString('\n')
				if err != nil || strings.TrimSpace(line) != "event: snapshot" {
					t.Errorf("missing SSE snapshot: %v", err)
				}
			}
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Errorf("GET %s: %d", path, resp.StatusCode)
			}
		}
		checkWrite := func(origin string, want int) {
			t.Helper()
			req, err := http.NewRequest("POST", base+"/api/interrupt", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("POST returned %d, want %d", resp.StatusCode, want)
			}
		}
		checkWrite(base, 204)
		if previous != "" {
			checkWrite(previous, 403)
		}
		previous = base
	}
}

func TestDashboardWritePolicy(t *testing.T) {
	s := NewServer(NewHub("mock", "", "", "zh"))
	handler := s.httpServer().Handler
	calls := 0
	s.OnInterrupt = func() { calls++ }
	s.OnInput = func(string) { calls++ }
	s.OnNewSession = func() { calls++ }
	const host = "192.168.1.10:8080"
	const origin = "http://" + host
	const jsonType = "application/json"
	const body = `{"text":"hello"}`
	for _, path := range []string{"/api/input", "/api/interrupt", "/api/new"} {
		for _, tc := range []struct {
			name, auth, source, media, data string
			status                          int
		}{
			{"LAN cookie", "cookie", origin, "application/json; charset=utf-8", body, 204},
			{"explicit token", "token", "", jsonType, body, 204},
			{"missing credentials", "", origin, jsonType, body, 403},
			{"wrong method", "cookie", origin, jsonType, body, 403},
			{"missing origin", "cookie", "", jsonType, body, 403},
			{"opaque", "cookie", "null", jsonType, body, 403},
			{"different port", "cookie", "http://192.168.1.10:9000", jsonType, body, 403},
			{"different scheme", "cookie", "https://" + host, jsonType, body, 403},
			{"foreign token request", "token", "http://example.org", jsonType, body, 403},
			{"duplicate origin", "cookie", origin, jsonType, body, 403},
			{"foreign host", "cookie", "http://example.org:8080", jsonType, body, 403},
			{"cross-site", "cookie", origin, jsonType, body, 403},
			{"missing type", "cookie", origin, "", body, 415},
			{"duplicate type", "cookie", origin, jsonType, body, 415},
			{"plain", "cookie", origin, "text/plain", body, 415},
			{"empty", "cookie", origin, jsonType, "", 400},
			{"null", "cookie", origin, jsonType, "null", 400},
			{"extra data", "cookie", origin, jsonType, body + " {}", 400},
		} {
			t.Run(strings.TrimPrefix(path, "/api/")+"/"+tc.name, func(t *testing.T) {
				r := httptest.NewRequest("POST", origin+path, strings.NewReader(tc.data))
				r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 8080}))
				if tc.auth == "cookie" {
					r.AddCookie(&http.Cookie{Name: "axoncode_token", Value: s.token})
				}
				if tc.auth == "token" {
					r.URL.RawQuery = "t=" + s.token
				}
				if tc.source != "" {
					r.Header.Set("Origin", tc.source)
				}
				if tc.media != "" {
					r.Header.Set("Content-Type", tc.media)
				}
				switch tc.name {
				case "wrong method":
					r.Method = http.MethodGet
				case "duplicate type":
					r.Header.Add("Content-Type", "text/plain")
				case "duplicate origin":
					r.Header.Add("Origin", "http://example.org")
				case "foreign host":
					r.Host = "example.org:8080"
				case "cross-site":
					r.Header.Set("Sec-Fetch-Site", "cross-site")
				}
				w := httptest.NewRecorder()
				calls = 0
				handler.ServeHTTP(w, r)
				want := 0
				if tc.status == 204 {
					want = 1
				}
				if w.Code != tc.status || calls != want {
					t.Errorf("status %d, calls %d; want %d, %d", w.Code, calls, tc.status, want)
				}
				if strings.Contains(w.Body.String(), s.token) || len(w.Header().Values("Set-Cookie")) > 0 {
					t.Error("response exposed credentials")
				}
			})
		}
	}
}
