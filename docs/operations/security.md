# Security

The wizard is for administrators only: everyone who can use it can change every
client configuration, reconfigure running clients and delete metric metadata.
There are no roles ([Vision](../concept/vision.md#decisions)). Protect it with
HTTP basic auth, either in the wizard or in a reverse proxy.

!!! danger "Without users and without a proxy there is no authentication"
    If neither `WIZARD_USERS`/`WIZARD_HTPASSWD` is set nor a reverse proxy
    authenticates, anyone who can reach the port has full access.

## Basic auth in the wizard

Set `WIZARD_HTPASSWD` to an htpasswd file or `WIZARD_USERS` to
`user:hash,user:hash`. Only bcrypt hashes are accepted:

```bash
htpasswd -B -c metricq-wizard.htpasswd alice
```

All pages and API endpoints then require basic auth, except `/api/health` and
`/prometheus`, which expose only status and counts.
Successful logins are cached for 10 minutes, so bcrypt runs once per user and
password, not per request. Use TLS (for example in the proxy): basic auth sends
the password with every request.

## Basic auth in nginx

```nginx
location / {
    auth_basic           "MetricQ Wizard";
    auth_basic_user_file /etc/nginx/metricq-wizard.htpasswd;
    proxy_pass           http://127.0.0.1:8080;
    proxy_set_header     Host $host;
    # live charts use WebSockets
    proxy_http_version   1.1;
    proxy_set_header     Upgrade $http_upgrade;
    proxy_set_header     Connection $connection_upgrade;
    proxy_read_timeout   1h;
}
```

with `map $http_upgrade $connection_upgrade { default upgrade; '' close; }` in
the `http` block. Make sure the wizard port is reachable only through the
proxy.

## Users

The user name is recorded with every [change](../usage/changes.md):

| Setup | User name |
| --- | --- |
| Users configured in the wizard | the authenticated user |
| `WIZARD_USER_HEADER` set (e.g. `X-Forwarded-User` from an OAuth2 proxy) | that header |
| otherwise | the user of a forwarded basic auth header (nginx forwards `Authorization` by default; the wizard does not check the password) |
| none of these | `anonymous` |

## Exposure

- **Credentials stay on the server.** AMQP, CouchDB and RabbitMQ API
  credentials are only used server-side. Configuration documents are shown in
  full, however, including any passwords that sources keep in their
  configuration (for example HTTP basic auth of `source-http` hosts).
- **Outgoing requests.** The `source-http` metric discovery makes the wizard
  fetch URLs taken from a source configuration. Anyone who can edit
  configurations can therefore make the wizard send requests into its network.
- **Cross-site requests.** Browsers attach cached basic auth credentials to
  requests from other sites, so every `POST`, `PUT` and `DELETE` is refused with
  `403` when `Sec-Fetch-Site` says it is not same-origin, or when its `Origin`
  host differs from the request host (ports are ignored, because proxies often
  drop them). Requests without both headers — scripts and `curl` — are
  accepted. A proxy that rewrites the `Host` header must keep it consistent with
  the browser's origin, otherwise legitimate writes are refused.
- Responses carry `X-Content-Type-Options: nosniff`. Templates are rendered
  with Go's `html/template`, which escapes all values.

## Recommendations

- Terminate TLS and authenticate in the reverse proxy (for example OAuth2
  proxy or basic auth), and restrict access to operators.
- Give the wizard its own RabbitMQ and CouchDB users with the
  [permissions it needs](configuration.md#required-permissions), not the admin
  account.
- Keep `wizard_changes` and `config_backup` — they are the audit log and the
  undo history of every change made through the wizard.
