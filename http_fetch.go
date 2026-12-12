package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"
)

// httpLogin is how metricq-source-http logs in to a host (login_type):
// none, basic (basic auth on every request), cookie (POST {"data": [user,
// password]} to login_path, then the session cookie) or redfish (POST to
// /redfish/v1/SessionService/Sessions, then the X-Auth-Token header).
type httpLogin struct {
	Type, User, Password, LoginPath string
	// SkipVerify mirrors verify_ssl: false (BMCs with self-signed certificates).
	SkipVerify bool
}

const redfishSessions = "/redfish/v1/SessionService/Sessions"

// fetchHTTPJSON reads a JSON object as the HTTP source would, for
// discovery. A Redfish session is closed again afterwards: BMCs allow only
// a few sessions at a time.
func fetchHTTPJSON(ctx context.Context, timeout time.Duration, baseURL, path string, login httpLogin) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if login.SkipVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // configured per host, as in the source
	}
	client := &http.Client{Transport: transport}
	defer transport.CloseIdleConnections()

	header := http.Header{}
	switch login.Type {
	case "", "none":
	case "basic":
		r, _ := http.NewRequest(http.MethodGet, baseURL, nil)
		r.SetBasicAuth(login.User, login.Password)
		header.Set("Authorization", r.Header.Get("Authorization"))
	case "cookie":
		if login.LoginPath == "" {
			return nil, fmt.Errorf("the cookie login needs a login path")
		}
		client.Jar, _ = cookiejar.New(nil)
		response, err := postJSON(ctx, client, baseURL+login.LoginPath, map[string]any{"data": []string{login.User, login.Password}})
		if err != nil {
			return nil, fmt.Errorf("login at %s failed: %v", login.LoginPath, err)
		}
		response.Body.Close()
	case "redfish":
		response, err := postJSON(ctx, client, baseURL+redfishSessions, map[string]any{"UserName": login.User, "Password": login.Password})
		if err != nil {
			return nil, fmt.Errorf("Redfish login failed: %v", err)
		}
		response.Body.Close()
		token := response.Header.Get("X-Auth-Token")
		if token == "" {
			return nil, fmt.Errorf("Redfish login answered without X-Auth-Token")
		}
		header.Set("X-Auth-Token", token)
		if location := response.Header.Get("Location"); location != "" {
			if !strings.Contains(location, "://") {
				location = baseURL + location
			}
			defer func() {
				// own short deadline: the request context may be used up
				closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if r, err := http.NewRequestWithContext(closeCtx, http.MethodDelete, location, nil); err == nil {
					r.Header.Set("X-Auth-Token", token)
					if response, err := client.Do(r); err == nil {
						response.Body.Close()
					}
				}
			}()
		}
	default:
		return nil, fmt.Errorf("unknown login type %q", login.Type)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		request.Header[k] = v
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%s answered %s", baseURL+path, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	object := map[string]any{}
	if err := decodeJSONBytes(body, &object); err != nil {
		return nil, fmt.Errorf("the answer is not a JSON object")
	}
	return object, nil
}

func postJSON(ctx context.Context, client *http.Client, rawURL string, payload any) (*http.Response, error) {
	body, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		return nil, fmt.Errorf("answered %s", response.Status)
	}
	return response, nil
}
