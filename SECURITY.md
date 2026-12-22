# Security

Please report vulnerabilities privately through [GitHub security advisories](https://github.com/BorjaOuterelo/cyclokeeper/security/advisories/new), not in a public issue. Only the latest release gets fixes.

The access key is the only thing protecting a server on the internet. Generate it with `openssl rand -hex 32`, serve only over HTTPS, and change it if it leaks.
