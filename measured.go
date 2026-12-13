package main

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

// Measured message rates: what RabbitMQ counts right now, as opposed to the
// rates the metadata declares. RabbitMQ counts per channel and per queue,
// not per binding, so there is a rate per client but none per edge.

// rateWindow averages the rates over the last minute (sample every 5 s):
// many sources send in bursts, an instant rate would often read 0.
const rateWindow = "msg_rates_age=60&msg_rates_incr=5"

// publishingConnections are the (lower-case) connection names, before the
// token, under which MetricQ clients publish data: "data connection <token>"
// (Python, C++ as "Data connection") and "transformer output <token>".
// Management and history connections only carry RPCs and history requests.
var publishingConnections = []string{"data connection ", "transformer output "}

// dataConnectionToken returns the client token of a data-publishing
// connection name.
func dataConnectionToken(name string) (string, bool) {
	lower := strings.ToLower(name)
	for _, prefix := range publishingConnections {
		if strings.HasPrefix(lower, prefix) {
			token := strings.TrimSpace(name[len(prefix):])
			return token, token != ""
		}
	}
	return "", false
}

type rabbitConnection struct {
	Name             string `json:"name"`
	Vhost            string `json:"vhost"`
	ClientProperties struct {
		ConnectionName string `json:"connection_name"`
	} `json:"client_properties"`
}

type rabbitChannel struct {
	Vhost             string `json:"vhost"`
	ConnectionDetails struct {
		Name string `json:"name"`
	} `json:"connection_details"`
	MessageStats json.RawMessage `json:"message_stats"`
}

type rabbitQueueStats struct {
	Name         string          `json:"name"`
	MessageStats json.RawMessage `json:"message_stats"`
}

// publishRate reads message_stats.publish_details.avg_rate (the average
// over rateWindow); RabbitMQ sends an empty list instead of an object when
// there are no stats yet.
func publishRate(stats json.RawMessage) float64 {
	var parsed struct {
		PublishDetails struct {
			AvgRate float64 `json:"avg_rate"`
		} `json:"publish_details"`
	}
	if len(stats) == 0 || stats[0] != '{' || json.Unmarshal(stats, &parsed) != nil {
		return 0
	}
	return parsed.PublishDetails.AvgRate
}

// measuredMessages holds the data messages per second per client token:
// Sent is published on its data connection, Received arrives in its data
// queues. A token is missing if RabbitMQ has nothing to attribute to it.
type measuredMessages struct {
	Sent, Received map[string]float64
}

// aggregateMessageRates attributes channel publish rates to the token of
// their data connection and data queue publish rates to their consumer
// (resolved like the topology edges); tokens are the known client tokens.
func aggregateMessageRates(vhost string, connections []rabbitConnection, channels []rabbitChannel, queues []rabbitQueueStats, tokens []string) measuredMessages {
	m := measuredMessages{Sent: map[string]float64{}, Received: map[string]float64{}}
	tokenOf := map[string]string{}
	for _, c := range connections {
		if c.Vhost != vhost {
			continue
		}
		if token, ok := dataConnectionToken(c.ClientProperties.ConnectionName); ok {
			tokenOf[c.Name] = token
		}
	}
	for _, ch := range channels {
		if token, ok := tokenOf[ch.ConnectionDetails.Name]; ok && ch.Vhost == vhost {
			m.Sent[token] += publishRate(ch.MessageStats)
		}
	}
	for _, q := range queues {
		if !strings.HasSuffix(q.Name, "-data") {
			continue
		}
		token, _ := resolveConsumerToken(q.Name, tokens)
		m.Received[token] += publishRate(q.MessageStats)
	}
	return m
}

// measuredMessageRates asks RabbitMQ for the current message rates of the
// data vhost.
func (s *service) measuredMessageRates(ctx context.Context, tokens []string) (measuredMessages, error) {
	base := strings.TrimRight(s.cfg.RabbitMQAPIURL, "/")
	vhost := url.PathEscape(s.cfg.RabbitMQDataVHost)
	var connections []rabbitConnection
	if err := rabbitGet(ctx, base+"/connections?columns=name,vhost,client_properties.connection_name", &connections); err != nil {
		return measuredMessages{}, err
	}
	var channels []rabbitChannel
	if err := rabbitGet(ctx, base+"/channels?columns=vhost,connection_details.name,message_stats.publish_details.avg_rate&"+rateWindow, &channels); err != nil {
		return measuredMessages{}, err
	}
	var queues []rabbitQueueStats
	if err := rabbitGet(ctx, base+"/queues/"+vhost+"?columns=name,message_stats.publish_details.avg_rate&"+rateWindow, &queues); err != nil {
		return measuredMessages{}, err
	}
	return aggregateMessageRates(s.cfg.RabbitMQDataVHost, connections, channels, queues, tokens), nil
}
