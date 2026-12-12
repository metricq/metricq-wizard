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

## Shibboleth (SAML) in Apache

With an institutional login (for example DFN-AAI), Apache with `mod_shib`
authenticates and passes the user name in a header; the wizard itself has no
users configured and trusts `WIZARD_USER_HEADER`. Install the Shibboleth
service provider (`libapache2-mod-shib` on Debian), register it with the
identity provider as usual, and make sure `shibboleth2.xml` maps an attribute
to `REMOTE_USER` (by default `eppn`, for example `alice@tu-dresden.de`).

```apache
<VirtualHost *:443>
    ServerName wizard.example.org
    # TLS settings as usual

    # the Shibboleth handler is answered by mod_shib, not the wizard
    ProxyPass        /Shibboleth.sso !
    ProxyPass        / http://127.0.0.1:8080/ upgrade=websocket
    ProxyPassReverse / http://127.0.0.1:8080/
    # the wizard compares Origin with Host for writes
    ProxyPreserveHost On

    <Location />
        AuthType shibboleth
        ShibRequestSetting requireSession 1
        # only operators: by user or by an attribute of the identity provider
        Require shib-attr eppn alice@tu-dresden.de bob@tu-dresden.de
        # Require shib-attr entitlement urn:mace:example.org:metricq-admin
    </Location>

    # health check and Prometheus without login (status and counts only)
    <LocationMatch "^/(api/health|prometheus)$">
        Require all granted
    </LocationMatch>

    # pass the Shibboleth user to the wizard; a header sent by the client is
    # always removed first, so it cannot be forged
    RequestHeader unset X-Wizard-User early
    RewriteEngine On
    RewriteCond %{LA-U:REMOTE_USER} (.+)
    RewriteRule .* - [E=WIZARD_USER:%1]
    RequestHeader set X-Wizard-User "%{WIZARD_USER}e" env=WIZARD_USER
</VirtualHost>
```

and run the wizard with

```bash
LISTEN_ADDR=127.0.0.1:8080
WIZARD_USER_HEADER=X-Wizard-User
```

`WIZARD_USERS` and `WIZARD_HTPASSWD` stay empty: configured users take
precedence over the header. Things to keep in mind:

- **Who may log in is decided in Apache** (`Require shib-attr …`), not in the
  wizard. Without such a line every member of the federation gets full access.
- **The wizard trusts the header.** It must listen only on `127.0.0.1` (or be
  firewalled) so nobody can reach it without Apache.
- **The recorded user** of every [change](../usage/changes.md) is the value of
  `REMOTE_USER`, so choose a stable, readable attribute (`eppn` rather than a
  persistent ID).
- **Session expiry.** When the Shibboleth session has expired, requests that
  the page sends in the background are redirected to the identity provider,
  where the browser blocks them as cross-origin requests. The wizard then
  asks `/api/session` without following redirects: a redirect (or `401`)
  means the login expired, and a banner *Your login has expired* with
  *Reload and log in* stays on top of the page and any open dialog; no
  answer at all means *The wizard is not reachable.* Reloading logs in
  again; input not yet saved on the page is lost. The session length is set
  in `shibboleth2.xml` (`<Sessions lifetime="28800" timeout="3600">`, in
  seconds). This works the same for other authenticating proxies (OAuth2
  proxy).
- Apache 2.4.47 or later is needed for `upgrade=websocket` (live charts).

## Users

The user name is recorded with every [change](../usage/changes.md):

| Setup | User name |
| --- | --- |
| Users configured in the wizard | the authenticated user |
| `WIZARD_USER_HEADER` set (e.g. `X-Forwarded-User` from an OAuth2 proxy, or [Shibboleth](#shibboleth-saml-in-apache)) | that header |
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

- Terminate TLS and authenticate in the reverse proxy (for example
  Shibboleth, OAuth2 proxy or basic auth), and restrict access to operators.
- Give the wizard its own RabbitMQ and CouchDB users with the
  [permissions it needs](configuration.md#required-permissions), not the admin
  account.
- Keep `wizard_changes` and `config_backup` — they are the audit log and the
  undo history of every change made through the wizard.
