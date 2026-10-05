package main

import (
	"os"
	"strings"
	"time"
)

type config struct {
	ListenAddr, MetricQServer, MetricQToken string
	CouchDBURL, RabbitMQAPIURL, WebDir      string
	RabbitMQDataVHost                       string
	Users, HtpasswdFile, UserHeader         string
	WebviewURL                              string
	RequiredFields                          []string
	RequestTimeout                          time.Duration
}

func configFromEnv() config {
	c := config{ListenAddr: ":8080", MetricQServer: "amqp://admin:admin@localhost:5672/", MetricQToken: "metricq-wizard", CouchDBURL: "http://admin:admin@localhost:5984", RabbitMQAPIURL: "http://admin:admin@localhost:15672/api", RabbitMQDataVHost: "/", RequestTimeout: 20 * time.Second}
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
	set("WIZARD_USERS", &c.Users)
	set("WIZARD_HTPASSWD", &c.HtpasswdFile)
	set("WIZARD_USER_HEADER", &c.UserHeader)
	set("WIZARD_WEBVIEW_URL", &c.WebviewURL)
	required := ""
	set("WIZARD_REQUIRED_FIELDS", &required)
	for _, field := range strings.Split(required, ",") {
		if field = strings.TrimSpace(field); field != "" {
			c.RequiredFields = append(c.RequiredFields, field)
		}
	}
	return c
}
