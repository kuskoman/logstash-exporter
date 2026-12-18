# Security upgrade notes

- **SEC-02** Configure the final Logstash URL. Scrapes and health checks reject redirects and require HTTP 200.

- **SEC-03** Discovered HTTPS targets must present valid certificates. Mount a private CA bundle and set SSL_CERT_FILE in the controller for private issuers.

- **SEC-09** HTTP defaults are 5s for headers, 15s for reads, 60s idle and at least 30s for writes. Positive read and write settings still override the defaults.

- **SEC-08** Correct missing password files and invalid CAs before reloading. Failed clients now report down without sending requests.

- **SEC-04** Use basic_auth instead of URL credentials. Userinfo, queries and fragments are rejected. Keep secrets out of paths and names, which remain public labels.

- **SEC-05** Use /version for public liveness. Configure probe credentials for /healthcheck when Basic Auth is enabled. Checks share one deadline, run at most eight requests concurrently and cache results for one second.

- **SEC-06** Each response is limited to 16 MiB after decompression. Up to four scrapes may run concurrently, each with eight targets per collector. Excess scrapes receive HTTP 503.

- **SEC-01** Use HTTP(S) root URLs with explicit ports. Pods must target their own IP and cannot use host networking. Services need a selector, a ClusterIP and a declared TCP port. Service labels now use the ClusterIP. Scope namespaces and apply egress policy as defense in depth.
