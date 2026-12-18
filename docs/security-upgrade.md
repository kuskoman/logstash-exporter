# Security upgrade notes

- **SEC-02** Configure the final Logstash URL. Scrapes and health checks reject redirects and require HTTP 200.

- **SEC-03** Discovered HTTPS targets must present valid certificates. Mount a private CA bundle and set SSL_CERT_FILE in the controller for private issuers.
