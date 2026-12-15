# SSL lifecycle orchestration — staging development batch

Adds `Lifecycle`, a fail-closed staging-only sequence for authorised school domains:
1. Generate HTTP-01 challenge vhost configuration.
2. Ask a privileged ChallengeActivator to activate the challenge.
3. Invoke the existing Issuer.
4. Verify certificate hostname, expiry and matching private key.
5. Always attempt challenge cleanup, including on failed issuance or cancellation.

The ChallengeActivator is an interface only. There is **no production Nginx adapter**, no automatic HTTPS activation, no renewal integration, and no connection to the certificate helper daemon yet. Do not deploy this as working SSL automation. The staging verifier checks leaf material, not public CA trust.

Apply from repo root: `tar -xzf ~/Downloads/educraft-ssl-lifecycle-batch.tar.gz`
Test: `cd host-executor && go test ./internal/certhelper`

No existing files are overwritten by this archive. Keep the change on the feature branch; don't deploy it.
