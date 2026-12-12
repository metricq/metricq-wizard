package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExpandHostlist(t *testing.T) {
	cases := map[string][]string{
		"node[01-03]":          {"node01", "node02", "node03"},
		"a[1,3]b,login1":       {"a1b", "a3b", "login1"},
		"r[1-2]n[8-9]":         {"r1n8", "r1n9", "r2n8", "r2n9"},
		"node[098-100]-bmc":    {"node098-bmc", "node099-bmc", "node100-bmc"},
		"single.example.com":   {"single.example.com"},
		" a , b ":              {"a", "b"},
		"taurusi[1001-1002].x": {"taurusi1001.x", "taurusi1002.x"},
	}
	for text, want := range cases {
		if got, err := expandHostlist(text); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q = %v, %v; want %v", text, got, err, want)
		}
	}
	for _, bad := range []string{"node[1-", "node[3-1]", "node]", "n[1-99999999]"} {
		if _, err := expandHostlist(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	if _, err := checkHostsAndNames("node[1-3]", []any{"a", "b"}); err == nil || !strings.Contains(err.Error(), "3 hosts but 2 names") {
		t.Fatalf("mismatch: %v", err)
	}
}

const ipmiTestConfig = `{"interval":10,"ipmi_hosts":[{"hosts":"node[01-03]-bmc","names":"site.node[01-03]","username":"admin","password":"secret",
 "sensors":{"power":{"name":"Power","unit":"W"},"psu":{"name":["PS1_Status","PS2_Status","PS3_Status","PS4_Status"],"plugin":"power_supply"}}}]}`

func TestIPMIHostGroups(t *testing.T) {
	cfg := cfgFrom(t, ipmiTestConfig)
	if _, ok := pluginFor("source-x", cfg).(ipmiPlugin); !ok {
		t.Fatal("ipmi_hosts selects the IPMI plugin")
	}
	p := ipmiPlugin{}
	items, _ := p.Items(context.Background(), pluginEnv{}, cfg)
	if len(items) != 1 || items[0].Metrics != 2 || !strings.HasPrefix(items[0].Description, "3 hosts") || strings.Contains(items[0].Description, "secret") {
		t.Fatalf("items = %+v", items)
	}
	list, _ := p.Metrics(context.Background(), pluginEnv{}, cfg, "0")
	if len(list.Metrics) != 2 || list.Metrics[0].Name != "site.node01.power" || list.Metrics[1].Values["records"] != "PS1_Status | PS2_Status | PS3_Status | PS4_Status" {
		t.Fatalf("metrics = %+v", list.Metrics)
	}
	values := url.Values{"records.power": {"Node Power"}, "offset.power": {"-5"}, "unit.power": {"W"}}
	if err := p.SaveMetrics(cfg, "0", []string{"power"}, values); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(cfg["ipmi_hosts"].([]any)[0].(map[string]any)["sensors"])
	if string(got) != `{"power":{"name":"Node Power","offset":-5,"unit":"W"}}` {
		t.Fatalf("sensors = %s", got)
	}
	// a plugin needs its number of records
	bad := url.Values{"hosts": {"node[01-03]-bmc"}, "names": {"site.node[01-03]"}, "username": {"admin"},
		"sensors": {`{"psu":{"name":["PS1_Status"],"plugin":"power_supply"}}`}}
	if _, _, err := p.SaveItem(cfg, "0", bad); err == nil || !strings.Contains(err.Error(), "needs 4 record names") {
		t.Fatalf("plugin sensors: %v", err)
	}
	bad.Set("sensors", `{"power":{"name":"Power"}}`)
	bad.Set("names", "site.node[01-02]")
	if _, _, err := p.SaveItem(cfg, "0", bad); err == nil || !strings.Contains(err.Error(), "3 hosts but 2 names") {
		t.Fatalf("host/name mismatch: %v", err)
	}
	// a new group needs a password; the empty password field keeps an existing one
	if _, _, err := p.SaveItem(cfg, "", url.Values{"hosts": {"x"}, "names": {"y"}, "username": {"u"}, "sensors": {`{}`}}); err == nil {
		t.Fatal("a new host group without password must be refused")
	}
	bad.Set("names", "site.node[01-03]")
	if _, _, err := p.SaveItem(cfg, "0", bad); err != nil || cfg["ipmi_hosts"].([]any)[0].(map[string]any)["password"] != "secret" {
		t.Fatalf("keep password: %v", err)
	}
	hits := locateInConfig("source-ipmi", cfg, "site.node02.power")
	if len(hits) != 1 || hits[0].URL != "/sources/source-ipmi?item=0" {
		t.Fatalf("locate = %+v", hits)
	}
}

func TestHTTPHostListKeepsItsForm(t *testing.T) {
	cfg := cfgFrom(t, `{"hosts":[{"hosts":["a","b"],"names":["p.a","p.b"],"metrics":{}}]}`)
	values := url.Values{"hosts": {"a,b"}, "names": {"p.a,p.b"}, "login_type": {"redfish"}, "user": {"u"}, "password": {"pw"}, "verify_ssl": {"true"}}
	if _, _, err := (httpPlugin{}).SaveItem(cfg, httpItemID(0, ""), values); err != nil {
		t.Fatal(err)
	}
	host := cfg["hosts"].([]any)[0].(map[string]any)
	if _, isList := host["hosts"].([]any); !isList || host["login_type"] != "redfish" || host["verify_ssl"] != false {
		t.Fatalf("host = %v", host)
	}
	values.Set("login_type", "cookie")
	if _, _, err := (httpPlugin{}).SaveItem(cfg, httpItemID(0, ""), values); err == nil || !strings.Contains(err.Error(), "login path") {
		t.Fatalf("cookie without login path: %v", err)
	}
	values.Set("hosts", "a,b,c")
	values.Set("login_type", "none")
	if _, _, err := (httpPlugin{}).SaveItem(cfg, httpItemID(0, ""), values); err == nil {
		t.Fatal("three hosts with two names must be refused")
	}
}

func TestFlattenJSONListsAndRedfishKeys(t *testing.T) {
	out := map[string]any{}
	flattenJSON("", map[string]any{"PowerControl": []any{map[string]any{"PowerConsumedWatts": 230.0, "Name": "x"}}, "Members@odata.count": 2.0, "Fan-1": 3.0}, out)
	if len(out) != 2 || out["PowerControl[0].PowerConsumedWatts"] != 230.0 || out["Fan-1"] != 3.0 {
		t.Fatalf("flattened = %v", out)
	}
	if got := httpMetricKey("PowerControl[0].PowerConsumedWatts"); got != "PowerControl.0.PowerConsumedWatts" {
		t.Fatalf("key = %s", got)
	}
	cfg := cfgFrom(t, `{"hosts":[{"hosts":"h","names":"p","metrics":{}}]}`)
	if err := (httpPlugin{}).SaveMetrics(cfg, httpItemID(0, "/redfish/v1/Chassis/1/Power"), []string{"PowerControl[0].PowerConsumedWatts"}, nil); err != nil {
		t.Fatal(err)
	}
	m := mapAt(cfg["hosts"].([]any)[0].(map[string]any), "metrics")["PowerControl.0.PowerConsumedWatts"].(map[string]any)
	if mapAt(m, "plugin_params")["json_path"] != "$.PowerControl[0].PowerConsumedWatts" {
		t.Fatalf("metric = %v", m)
	}
}

func TestFetchHTTPJSONLogins(t *testing.T) {
	var deleted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == redfishSessions:
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["UserName"] != "u" || body["Password"] != "pw" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("X-Auth-Token", "tok")
			w.Header().Set("Location", redfishSessions+"/1")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && r.URL.Path == redfishSessions+"/1" && r.Header.Get("X-Auth-Token") == "tok":
			deleted.Store(true)
		case r.Method == http.MethodPost && r.URL.Path == "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "c"})
		case r.URL.Path == "/data":
			user, password, basic := r.BasicAuth()
			cookie, _ := r.Cookie("session")
			if r.Header.Get("X-Auth-Token") == "tok" || (basic && user == "u" && password == "pw") || (cookie != nil && cookie.Value == "c") {
				_, _ = w.Write([]byte(`{"v": 1}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	for _, login := range []httpLogin{{Type: "redfish", User: "u", Password: "pw"}, {Type: "basic", User: "u", Password: "pw"}, {Type: "cookie", User: "u", Password: "pw", LoginPath: "/login"}} {
		if object, err := fetchHTTPJSON(ctx, 5*time.Second, server.URL, "/data", login); err != nil || object["v"] == nil {
			t.Errorf("%s: %v, %v", login.Type, object, err)
		}
	}
	if !deleted.Load() {
		t.Error("the Redfish session must be closed again")
	}
	if _, err := fetchHTTPJSON(ctx, 5*time.Second, server.URL, "/data", httpLogin{Type: "redfish", User: "u", Password: "wrong"}); err == nil || !strings.Contains(err.Error(), "Redfish login failed") {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := fetchHTTPJSON(ctx, 5*time.Second, server.URL, "/data", httpLogin{}); err == nil {
		t.Error("no login must fail")
	}
}
