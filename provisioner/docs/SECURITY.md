# Provisioner security notes

The Central client signs each request with:

```text
HTTP_METHOD\nESCAPED_PATH\nRAW_QUERY\nTIMESTAMP\nNONCE\nSHA256_HEX_OF_REQUEST_BODY
```

The signature is base64url-encoded HMAC-SHA256. Central enforces a five-minute timestamp window and stores `(provisioner_id, nonce)` for replay protection. The lease token is returned only by a successful claim and is sent in the JSON body of heartbeat, step, complete and fail requests.

The worker must stop infrastructure work when a heartbeat fails. A host adapter must also use a per-deployment lock and reconcile existing resources before changing anything. The current source intentionally does not include privileged host adapters; do not run it with Docker or database credentials and expect provisioning to occur.
