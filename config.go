package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type config struct {
	ListenAddr, MetricQServer, MetricQToken string
	CouchDBURL, RabbitMQAPIURL, WebDir      string
	RabbitMQDataVHost                       string
	Users, HtpasswdFile, UserHeader         string
	WebviewURL, CodexURL                    string
	CombinatorURLs                          map[string]string
	RequiredFields                          []string
	RequestTimeout, HealthInterval          time.Duration
	BacklogThreshold                        int
	// RateCheckPerScan is how many metrics a full health scan checks for a
	// sampling rate that differs from the metadata; 0 disables the check there.
	RateCheckPerScan int
	// DataDir holds the wizard's SQLite database; empty keeps issues in memory.
	DataDir string
}

func configFromEnv() config {
	c := config{ListenAddr: ":8080", MetricQServer: "amqp://admin:admin@localhost:5672/", MetricQToken: "metricq-wizard", CouchDBURL: "http://admin:admin@localhost:5984", RabbitMQAPIURL: "http://admin:admin@localhost:15672/api", RabbitMQDataVHost: "/", RequestTimeout: 20 * time.Second, HealthInterval: 15 * time.Minute, BacklogThreshold: 10000, RateCheckPerScan: 500}
	set := func(key string, dst *string) {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			*dst = v
		}
	}
	set("LISTEN_ADDR", &c.ListenAddr)
	set("METRICQ_SERVER", &c.MetricQServer)
	set("METRICQ_TOKEN", &c.MetricQToken)
	set("COUCHDB_URL", &c.CouchDBURL)
	set("RABBITMQ_API_URL", &c.RabbitMQAPIURL)
	set("RABBITMQ_DATA_VHOST", &c.RabbitMQDataVHost)
	set("WEB_DIR", &c.WebDir)
	set("WIZARD_DATA_DIR", &c.DataDir)
	set("WIZARD_USERS", &c.Users)
	set("WIZARD_HTPASSWD", &c.HtpasswdFile)
	set("WIZARD_USER_HEADER", &c.UserHeader)
	set("WIZARD_WEBVIEW_URL", &c.WebviewURL)
	set("WIZARD_CODEX_URL", &c.CodexURL)
	combinators := ""
	set("WIZARD_COMBINATOR_STATE", &combinators)
	c.CombinatorURLs = parseTokenURLs(combinators)
	if v := strings.TrimSpace(os.Getenv("WIZARD_HEALTH_INTERVAL")); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.HealthInterval = d
		} else if v == "0" {
			c.HealthInterval = 0
		}
	}
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("WIZARD_RATE_CHECK_PER_SCAN"))); err == nil && v >= 0 {
		c.RateCheckPerScan = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("WIZARD_BACKLOG_THRESHOLD"))); err == nil && v > 0 {
		c.BacklogThreshold = v
	}
	required := ""
	set("WIZARD_REQUIRED_FIELDS", &required)
	for _, field := range strings.Split(required, ",") {
		if field = strings.TrimSpace(field); field != "" {
			c.RequiredFields = append(c.RequiredFields, field)
		}
	}
	return c
}
