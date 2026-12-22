# Running on a Synology NAS

You need DSM 7.2 or later with **Container Manager**, a domain name pointing at your home, and ports 80 and 443 forwarded to the NAS.

1. **Start the container.** Follow [Install](../README.md#install) over SSH in a folder such as `/volume1/docker/cyclokeeper`.
2. **Add the reverse proxy.** In **Control Panel → Login Portal → Advanced → Reverse Proxy**, create an entry:
   - Source: HTTPS, your hostname, port 443
   - Destination: HTTP, `localhost`, port 8090
3. **Get a certificate.** In **Control Panel → Security → Certificate**, add a Let's Encrypt certificate for the hostname. A separate certificate leaves the ones your other services use untouched. Then, under **Settings**, choose it for the hostname.
4. **Check it.** From outside your home network, `https://your-hostname/healthz` should answer `ok`, and `/mcp` should answer `unauthorized`.

To update, change the version in `compose.yaml` if needed, then run `docker compose pull && docker compose up -d`.
