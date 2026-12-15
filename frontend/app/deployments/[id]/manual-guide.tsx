'use client';

import { useState } from 'react';
import { post, str, Row } from '@/lib/api';
import styles from '../../dashboard.module.css';

type ManualGuideProps = {
  detail: Row;
  canManage: boolean;
  onComplete: () => void;
};

function Code({ children }: { children: string }) {
  return <pre style={{ overflowX: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', padding: 12, background: '#f4f7fa', borderRadius: 8 }}><code>{children}</code></pre>;
}

export function ManualGuide({ detail, canManage, onComplete }: ManualGuideProps) {
  const [verified, setVerified] = useState(false);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const domain = str(detail.domain).replace(/^https?:\/\//, '').replace(/\/$/, '');
  const slug = str(detail.deployment_slug);
  const appImage = str(detail.app_image);
  const webImage = str(detail.web_image);
  const url = `https://${domain}/`;

  async function complete() {
    setBusy(true);
    setMessage('');
    try {
      await post(`/provisioning/${encodeURIComponent(str(detail.id))}/manual-complete`, { url_check_passed: true });
      onComplete();
    } catch (error) {
      setMessage((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  if (!canManage || !['pending_approval', 'approved', 'failed', 'manual_deployment'].includes(str(detail.status))) return null;

  const identity = `SCHOOL_SLUG='${slug}'
DOMAIN='${domain}'
APP_IMAGE='${appImage}'
WEB_IMAGE='${webImage}'`;
  const dnsChecks = `# Run from your workstation; compare the address with the VPS public IP
dig +short A ${domain}
dig +short AAAA ${domain}
set -o pipefail
curl -sSI --connect-timeout 5 --max-time 15 'http://${domain}/' | sed -n '1,8p'

# Run on the VPS; verify the shared gateway listens on ports 80 and 443
ss -ltn | grep -E ':(80|443)[[:space:]]'`;
  const runtimeDiscovery = `# List current runtime containers. Identify the shared Laravel app and shared web service.
docker ps --format 'table {{.Names}}\\t{{.Image}}\\t{{.Status}}\\t{{.Ports}}'

# Enter the names of the existing shared services, not school-specific containers
read -r -p 'Shared Laravel app container: ' SHARED_APP_CONTAINER
read -r -p 'Shared web container: ' SHARED_WEB_CONTAINER
docker inspect "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER" --format '{{.Name}} image={{.Config.Image}} image_id={{.Image}} state={{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}not-configured{{end}}'`;
  const imageChecks = `# Confirm the running shared services use the reviewed release; don't pull or start new containers per school
docker image inspect "$APP_IMAGE" --format '{{range .RepoDigests}}{{println .}}{{end}}'
docker image inspect "$WEB_IMAGE" --format '{{range .RepoDigests}}{{println .}}{{end}}'
docker inspect "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER" --format '{{.Name}} {{.Config.Image}}'`;
  const mysqlChecks = `# Get these values from the approved school database/secret handoff; don't guess their names
read -r -p 'School database name: ' SCHOOL_DB
read -r -p 'Path to protected MySQL client defaults file for this school: ' MYSQL_CNF

# This must connect as the school-scoped account and return this school's database name
mysql --defaults-extra-file="$MYSQL_CNF" "$SCHOOL_DB" -NBe 'SELECT DATABASE();'

# Show file ownership and mode only; never print the file contents
stat -c '%a %U:%G %n' "$MYSQL_CNF"`;
  const redisChecks = `# Enter the endpoint and username provided by the approved Redis ACL handoff
read -r -p 'Redis host: ' REDIS_HOST
read -r -p 'Redis port: ' REDIS_PORT
read -r -p 'School Redis ACL username: ' REDIS_USER
redis-cli -h "$REDIS_HOST" -p "$REDIS_PORT" --user "$REDIS_USER" --askpass PING`;
  const runtimeHealth = `# Shared app and web services should remain the same containers for every school
docker inspect "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER" --format '{{.Name}} state={{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}not-configured{{end}}'
docker logs --tail 100 "$SHARED_APP_CONTAINER"
docker logs --tail 100 "$SHARED_WEB_CONTAINER"

# Verify this school is registered in the app's tenant/domain configuration using the app's documented diagnostic.
# Do not use a guessed artisan command or expose environment variables; record the exact diagnostic and result.`;
  const nginxDiscovery = `# Identify the existing shared gateway implementation
docker ps --format '{{.Names}}\\t{{.Image}}' | grep -i nginx
systemctl is-active nginx`;
  const nginxDockerChecks = `# Use only if the shared Nginx gateway runs in Docker
read -r -p 'Verified shared Nginx container name: ' NGINX_CONTAINER
docker exec "$NGINX_CONTAINER" nginx -t
docker exec "$NGINX_CONTAINER" nginx -T 2>/dev/null | grep -F -A10 -B2 'server_name ${domain}'`;
  const nginxHostChecks = `# Use only if Nginx runs directly on the VPS host
sudo nginx -t
sudo nginx -T 2>/dev/null | grep -F -A10 -B2 'server_name ${domain}'`;
  const tlsChecks = `# HTTP should redirect to this school's HTTPS hostname
curl -sSI --max-time 15 "http://${domain}/" | sed -n '1,12p'

# HTTPS must validate normally; do not add -k or disable certificate validation
curl -fsSIL --max-time 20 "https://${domain}/" -o /dev/null -w 'HTTPS final status=%{http_code}\\n'
set -o pipefail
printf '\\n' | openssl s_client -connect "${domain}:443" -servername "${domain}" -verify_return_error 2>&1 | grep -E 'Verify return code: 0|Verification: OK'`;
  const browserCheck = `curl -fsSIL --max-time 20 'https://${domain}/' -o /dev/null -w 'HTTPS final status=%{http_code}\\n'`;

  return <section className={styles.panel}>
    <h2>Manual deployment runbook · shared runtime</h2>
    <p><strong>Target model:</strong> all schools share the Laravel app, web runtime, Nginx, MySQL server and Redis service. Each school has its own database and credentials, domain-to-school mapping, storage scope, Redis key/queue scope and AI credentials. The slug below identifies this school's tenant data; it is not a Docker Compose project or a request to create another app/web runtime.</p>
    <p><strong>School:</strong> {str(detail.school_name)} · <strong>Tenant identifier:</strong> <code>{slug}</code> · <strong>Domain:</strong> <code>{domain}</code></p>
    <div role="note" style={{ border: '1px solid #c28b12', background: '#fff8e6', borderRadius: 8, padding: 14, margin: '16px 0' }}>
      <strong>Architecture verification required</strong>
      <p style={{ marginBottom: 0 }}>This Central repository does not contain the Laravel school application. Before production data is used, confirm that the shared app release has a documented domain-to-tenant resolver and has passed cross-school isolation checks for database access, files, cache, Redis, queues and AI credentials. If those capabilities or diagnostics are unavailable, stop here. Do not create per-school app/web containers or mark the school live.</p>
    </div>
    <p>Set these non-secret values in your VPS shell. The shared containers must already be running; this runbook does not create another runtime.</p>
    <Code>{identity}</Code>
    <ol style={{ display: 'grid', gap: 20, paddingLeft: 24 }}>
      <li><strong>Review the school and tenant record.</strong> Confirm the school name, generated identifier, domain and shared app release in Configuration review. Register this domain to this tenant through the shared application's documented tenant-management process. Do not derive a database name from the slug unless the approved database plan says to. <p><strong>Verified when:</strong> the app's documented diagnostic or operator console shows this exact domain resolves to this exact school identifier. A Central provisioning request alone does not prove the Laravel app knows this tenant.</p></li>
      <li><strong>Verify DNS and the shared gateway.</strong> Run DNS and HTTP checks from your workstation and the listener check on the VPS. <Code>{dnsChecks}</Code><p><strong>Verified when:</strong> DNS resolves to the VPS public IP, the HTTP request reaches the gateway, and the shared gateway listens on 80 and 443. An existing default response is acceptable before the new host route is added; a timeout or refusal is not.</p></li>
      <li><strong>Verify the shared application release.</strong> Identify the existing shared Laravel and web containers; do not create containers named from this school's slug. Then verify their image references and health. <Code>{runtimeDiscovery}</Code><Code>{imageChecks}</Code><p><strong>Verified when:</strong> the shared app and web services are running the approved release and remain the same shared services used by existing schools. Image pulls are release maintenance and are not repeated for each school.</p></li>
      <li><strong>Create this school's database and deliver credentials.</strong> Use the VPS's approved MySQL administration process to create a separate database and least-privilege account. Deliver credentials through the protected application secret mechanism, with access restricted to the shared app service. Never pass passwords on command lines, paste them in Central, or print environment variables. <Code>{mysqlChecks}</Code><p><strong>Verified when:</strong> the probe, using this school's restricted database credentials, returns this school's database name. The application owner must also verify that requests for this domain select this database, not a default or another school's database.</p></li>
      <li><strong>Configure school storage and shared Redis isolation.</strong> Create a dedicated storage path and backup policy through the established VPS process. Configure a school-specific Redis ACL or namespaced key and queue prefix in the application. <Code>{redisChecks}</Code><p><strong>Verified when:</strong> Redis returns <code>PONG</code> for the school ACL, and the shared app's documented diagnostics prove this tenant uses the expected key prefix, queue scope and storage path. A Redis ping alone does not prove tenant isolation.</p></li>
      <li><strong>Verify tenant isolation before adding live traffic.</strong> Use two non-production test schools with distinct test users and data. Test that each domain resolves to its own tenant/database, and that users from one school cannot read or change the other school's records, files, cached values or queued jobs. Confirm AI credentials and permissions are selected per school. <p><strong>Verified when:</strong> the Laravel release has documented passing isolation evidence for every boundary above, including negative cross-school access tests. Do not perform destructive tests against live school data.</p></li>
      <li><strong>Add this hostname to the shared gateway.</strong> Configure Nginx to route <code>{domain}</code> to the existing shared web/app upstream. Do not point it to a school-specific container alias. First identify the gateway, then use only the matching validation commands. <Code>{nginxDiscovery}</Code><details><summary>Docker Nginx checks</summary><Code>{nginxDockerChecks}</Code></details><details><summary>Host Nginx checks</summary><Code>{nginxHostChecks}</Code></details><p><strong>Verified when:</strong> the config test passes, the server block includes <code>{domain}</code>, and its upstream is the same shared runtime used by existing schools. After a successful test, reload that gateway only.</p></li>
      <li><strong>Issue and verify the domain certificate.</strong> Use the VPS's established production Certbot process for <code>{domain}</code>. The certificate helper in this repository is staging-only. <Code>{tlsChecks}</Code><p><strong>Verified when:</strong> HTTP redirects to HTTPS, the normal curl check succeeds, and OpenSSL reports verification return code 0 for this exact hostname.</p></li>
      <li><strong>Complete installation and school-specific checks.</strong> Open <a href={url} target="_blank" rel="noreferrer">{url}</a>. Confirm the installer is operating on this school's database and storage, create its administrator account, and sign in. Check the application logs and use its documented tenant diagnostic to confirm the resolved school identifier. <p><strong>Verified when:</strong> the correct school's installer and dashboard load over trusted HTTPS, sign-in works, and a final cross-school isolation check still passes.</p></li>
    </ol>
    <details style={{ marginTop: 16 }}><summary>Shared runtime health and diagnostics</summary><Code>{runtimeHealth}</Code><p>Inspect logs locally and remove passwords, tokens, cookies, connection strings, environment values and student data before sharing any output.</p></details>
    <details style={{ marginTop: 12 }}><summary>Recovery</summary><ul>
      <li>DNS or certificate failure: leave this hostname unavailable; do not point it at another school's tenant.</li>
      <li>Tenant mapping or isolation failure: remove or disable the new domain mapping and stop onboarding until the application owner fixes and re-tests tenant selection.</li>
      <li>Database or Redis failure: preserve the shared runtime and existing schools; repair only this school's grants, credentials or namespace.</li>
      <li>Gateway validation failure: restore the last known-good host configuration and do not reload.</li>
      <li>Application failure: use the shared app's release rollback procedure. Back up and preserve every school's persistent data.</li>
    </ul></details>
    <div style={{ marginTop: 20, paddingTop: 16, borderTop: '1px solid #e5eaf0' }}>
      <h3>Final verification from outside the VPS</h3>
      <Code>{browserCheck}</Code>
      <ol>
        <li>Open the URL directly and check the expected school's name and content.</li>
        <li>Confirm the certificate is trusted and names <code>{domain}</code>; confirm HTTP redirects to HTTPS.</li>
        <li>Complete installation and administrator sign-in against this school's separate database.</li>
        <li>Repeat the non-production cross-school access checks and confirm shared services remain healthy.</li>
      </ol>
      <p>A dashboard “Failed to fetch” can be caused by cross-origin browser restrictions. Open the URL directly and use the command and application diagnostics above.</p>
      <label style={{ display: 'flex', gap: 8, alignItems: 'flex-start', marginTop: 12 }}><input type="checkbox" checked={verified} onChange={event => setVerified(event.target.checked)} />I verified the shared-runtime tenant mapping, separate database, Redis/storage isolation, HTTPS, installer, sign-in and cross-school tests described above.</label>
      {message && <p role="status" className="error">{message}</p>}
      {str(detail.status) === 'manual_deployment' && <p className="success">Manual deployment success was recorded in Central's audit history.</p>}
      {verified && str(detail.status) !== 'manual_deployment' && <button className="btn" disabled={busy} style={{ marginTop: 12 }} onClick={() => void complete()}>{busy ? 'Recording…' : 'Record manual deployment success'}</button>}
    </div>
  </section>;
}
