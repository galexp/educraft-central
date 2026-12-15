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
  const [urlVerified, setUrlVerified] = useState(false);
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const domain = str(detail.domain).replace(/^https?:\/\//, '').replace(/\/$/, '');
  const appImage = str(detail.app_image);
  const webImage = str(detail.web_image);
  const slug = str(detail.deployment_slug);
  const project = `educraft-school-${slug}`;
  const url = `https://${domain}/`;
  const appContainer = `${project}-app`;
  const webContainer = `${project}-web`;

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

  const variables = `DOMAIN='${domain}'
PROJECT='${project}'
APP_IMAGE='${appImage}'
WEB_IMAGE='${webImage}'
APP_CONTAINER="${'${PROJECT}'}-app"
WEB_CONTAINER="${'${PROJECT}'}-web"`;
  const dnsCommands = `# Run from your workstation; compare these addresses with the VPS public IP\ndig +short A ${domain}\ndig +short AAAA ${domain}\nset -o pipefail\ncurl -sSI --connect-timeout 5 --max-time 15 'http://${domain}/' | sed -n '1,8p'\n\n# Run on the VPS; confirm the existing gateway listens on ports 80 and 443\nss -ltn | grep -E ':(80|443)[[:space:]]'`;
  const imageChecks = `docker pull ${appImage}\ndocker pull ${webImage}\ndocker image inspect "$APP_IMAGE" --format '{{range .RepoDigests}}{{println .}}{{end}}'\ndocker image inspect "$WEB_IMAGE" --format '{{range .RepoDigests}}{{println .}}{{end}}'\n\n# Each RepoDigest output must include the matching sha256 digest shown above`;
  const storageChecks = `# Enter the deployment directory specified by your VPS procedure\nread -r -p 'School deployment directory: ' SCHOOL_DIR\ntest -f "$SCHOOL_DIR/compose.yml" && docker compose -p "$PROJECT" -f "$SCHOOL_DIR/compose.yml" config --quiet && echo 'Compose configuration: valid'`;
  const networkChecks = `# Check the approved school routing network exists\ndocker network inspect educraft360-school-routing --format 'network={{.Name}} internal={{.Internal}}'\n\n# List the rendered services; confirm they match the reviewed VPS template\ndocker compose -p "$PROJECT" -f "$SCHOOL_DIR/compose.yml" config --services`;
  const startAndHealth = `# Run only after the reviewed school Compose file passes config validation\ndocker compose -p "$PROJECT" -f "$SCHOOL_DIR/compose.yml" up -d\n\n# Verify the school services, network isolation, published ports and persistent mounts\ndocker compose -p "$PROJECT" -f "$SCHOOL_DIR/compose.yml" ps\ndocker inspect "$APP_CONTAINER" "$WEB_CONTAINER" --format '{{.Name}} state={{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}not-configured{{end}}'\ndocker inspect "$APP_CONTAINER" "$WEB_CONTAINER" --format '{{.Name}} networks={{range $name, $net := .NetworkSettings.Networks}}{{$name}} {{end}} ports={{json .HostConfig.PortBindings}} mounts={{range .Mounts}}{{.Name}}:{{.Destination}} {{end}}'\n\n# Verify Laravel can connect to this school's database and Redis using its configured secrets\ndocker exec "$APP_CONTAINER" php -r '$app=require "bootstrap/app.php"; $app->make(Illuminate\\Contracts\\Console\\Kernel::class)->bootstrap(); Illuminate\\Support\\Facades\\DB::select("SELECT 1"); echo "database=ok\\n"; echo "redis=".Illuminate\\Support\\Facades\\Redis::connection()->ping()."\\n";'\n\n# Inspect recent application logs locally; redact secrets before sharing\ndocker logs --tail 100 "$APP_CONTAINER"\ndocker logs --tail 100 "$WEB_CONTAINER"`;
  const nginxDiscovery = `# Check whether Nginx runs in Docker or as a host service\ndocker ps --format '{{.Names}}\\t{{.Image}}' | grep -i nginx\nsystemctl is-active nginx`;
  const nginxDockerChecks = `# Use only if the gateway is the Docker Nginx container\nread -r -p 'Verified Nginx container name: ' NGINX_CONTAINER\ndocker exec "$NGINX_CONTAINER" nginx -t\ndocker exec "$NGINX_CONTAINER" nginx -T 2>/dev/null | grep -F -A10 -B2 'server_name ${domain}'`;
  const nginxHostChecks = `# Use only if Nginx runs directly on the VPS host\nsudo nginx -t\nsudo nginx -T 2>/dev/null | grep -F -A10 -B2 'server_name ${domain}'`;
  const tlsChecks = `# HTTP should redirect to the HTTPS URL\ncurl -sSI --max-time 15 "http://${'${DOMAIN}'}/" | sed -n '1,12p'\n\n# HTTPS should return the site's expected final status without disabling certificate checks\ncurl -fsSIL --max-time 20 "https://${'${DOMAIN}'}/" -o /dev/null -w 'HTTPS final status=%{http_code}\\n'\n\n# Certificate verification must report success for this hostname\nset -o pipefail\nprintf '\\n' | openssl s_client -connect "${'${DOMAIN}'}:443" -servername "${'${DOMAIN}'}" -verify_return_error 2>&1 | grep -E 'Verify return code: 0|Verification: OK'`;
  const outsideCheck = `curl -fsSIL --max-time 20 'https://${domain}/' -o /dev/null -w 'HTTPS final status=%{http_code}\\n'`;
  const diagnostics = `docker ps --filter name=${project}\ndocker logs --tail 100 ${appContainer}\ndocker logs --tail 100 ${webContainer}\ndocker inspect ${appContainer} --format '{{json .State.Health}}'\ndocker inspect ${webContainer} --format '{{json .State.Health}}'`;

  return <section className={styles.panel}>
    <h2>Manual deployment runbook</h2>
    <p>Each stage below has a verification command and a clear success result. Use the established VPS procedure for creating secrets, databases, Redis access and Nginx configuration; those commands depend on the server's actual setup and are not guessed here. Do not paste secrets into these commands or share raw environment files.</p>
    <p><strong>School:</strong> {str(detail.school_name)} · <strong>Domain:</strong> {domain} · <strong>Project:</strong> {project}</p>
    <p>Start one VPS shell session and set these values for the commands below:</p>
    <Code>{variables}</Code>
    <ol style={{ display: 'grid', gap: 20, paddingLeft: 24 }}>
      <li><strong>Confirm the request details.</strong> Check the school name, deployment slug, target, domain, app image and web image in Configuration review. If any value is wrong, stop and correct the school request before creating resources. <p><strong>Verified when:</strong> every value matches the school request and the images use the approved sha256 digests.</p></li>
      <li><strong>Check DNS and gateway reachability before changing the route.</strong> Run the DNS and curl commands from your workstation, then run the listener check on the VPS. A 404 or default page from the existing gateway is okay at this stage; connection timeout or refusal is not. <Code>{dnsCommands}</Code><p><strong>Verified when:</strong> DNS resolves to the VPS public IP, the HTTP request reaches the gateway, and the VPS shows listeners on 80 and 443. If DNS does not match, stop and fix it before continuing.</p></li>
      <li><strong>Pull and verify the approved immutable images.</strong> Run on the VPS as the same user who authenticated Docker to GHCR. <Code>{imageChecks}</Code><p><strong>Verified when:</strong> both pulls succeed and each image inspection shows the exact expected sha256 digest. Never substitute a mutable tag.</p></li>
    </ol>
    <ol start={4} style={{ display: 'grid', gap: 20, paddingLeft: 24 }}>
      <li><strong>Prepare application secrets and persistent storage.</strong> Use the VPS secret-management process to create unique school credentials, a restricted database user, school-specific Redis access and backups. Store secrets in the approved service-owned file; do not put them in chat, shell history or command arguments. <p><strong>Verified when:</strong> the VPS procedure confirms the school database/user and Redis ACL or key prefix exist, and the school backup location is configured. After starting the app, use the database/Redis connection check in step 6.</p></li>
      <li><strong>Validate the school Compose configuration and network plan.</strong> Create the Compose file using the VPS's reviewed template, then run this check. It prompts for the school directory because that path is specific to your VPS procedure. <Code>{storageChecks}</Code><Code>{networkChecks}</Code><p><strong>Verified when:</strong> Compose validation says valid, the listed services match the reviewed template, and <code>educraft360-school-routing</code> exists. If the approved routing network is missing or the output differs, stop and ask for the VPS network details before starting containers. Step 6 checks the running containers' networks, ports and mounts.</p></li>
      <li><strong>Start the school services and verify health and data connections.</strong> Run the start command only after the reviewed school Compose file passes validation; the rest of the block checks the resulting containers. <Code>{startAndHealth}</Code><p><strong>Verified when:</strong> both containers show running; any configured health check says healthy; Laravel prints <code>database=ok</code> and Redis returns <code>PONG</code> or its successful equivalent; logs have no connection or startup errors. If the image has no health check, the database/Redis probes and outside URL checks are required.</p></li>
      <li><strong>Configure and validate the Nginx route.</strong> Add the host through the current gateway include mechanism. First identify where Nginx runs, then use only the matching check below. <Code>{nginxDiscovery}</Code><details><summary>Docker Nginx checks</summary><Code>{nginxDockerChecks}</Code></details><details><summary>Host Nginx checks</summary><Code>{nginxHostChecks}</Code></details><p><strong>Verified when:</strong> <code>nginx -t</code> reports syntax is ok and test is successful, and the displayed server block names <code>{domain}</code> and routes to <code>{webContainer}</code>. Then reload the same verified gateway: use <code>docker exec "$NGINX_CONTAINER" nginx -s reload</code> for Docker Nginx, or <code>sudo systemctl reload nginx</code> for host Nginx. Do not reload if the config test fails.</p></li>
      <li><strong>Issue and verify trusted HTTPS.</strong> Use the established production Certbot process for <code>{domain}</code>; this repository's certificate helper is staging-only. Then run the checks below from outside the VPS. <Code>{tlsChecks}</Code><p><strong>Verified when:</strong> HTTP redirects to HTTPS, curl succeeds without bypassing certificate validation, and OpenSSL reports verification return code 0. If Certbot or any check fails, do not mark the deployment successful.</p></li>
      <li><strong>Finish school installation.</strong> Open <a href={url} target="_blank" rel="noreferrer">{url}</a>, complete the installer, create the administrator account with a secure one-time handoff, and sign in. <p><strong>Verified when:</strong> the school dashboard loads after sign-in and the app/web health checks still pass.</p></li>
    </ol>
    <details style={{ marginTop: 16 }}><summary>Container and health diagnostics</summary><Code>{diagnostics}</Code><p>Before sharing diagnostic output, remove passwords, tokens, cookies, connection strings, environment values and student data.</p></details>
    <details style={{ marginTop: 12 }}><summary>Recovery when a check fails</summary><ul>
      <li>DNS failure: correct the record, wait for propagation, then check from outside the VPS.</li>
      <li>Container failure: inspect health and recent logs, correct the school-specific configuration, then restart only this school project.</li>
      <li>Nginx validation failure: restore the last known-good school config and leave the gateway unreloaded.</li>
      <li>Certificate failure: keep the HTTPS route unpublished until trusted certificate issuance and verification succeed.</li>
      <li>Application or installer failure: preserve logs, back up the school's data, and repair the school-specific service without deleting persistent volumes.</li>
    </ul></details>
    <div style={{ marginTop: 20, paddingTop: 16, borderTop: '1px solid #e5eaf0' }}>
      <h3>Verify from outside the VPS</h3>
      <ol>
        <li>Open the school URL and confirm the expected school site loads.</li>
        <li>Confirm the address bar shows HTTPS with a valid certificate for <code>{domain}</code>.</li>
        <li>Confirm HTTP redirects to HTTPS and the site survives a page refresh.</li>
        <li>Sign in as the school administrator and verify the installer is complete.</li>
        <li>Check the app and web container health again on the VPS after these browser tests.</li>
      </ol>
      <p>Run this URL response check from your workstation after HTTPS is configured:</p>
      <Code>{outsideCheck}</Code>
      <p>A “Failed to fetch” message in the dashboard can be caused by browser cross-origin restrictions, even when the site is reachable. Open the URL directly and use the checks above; the dashboard no longer treats a CORS fetch as proof that the site is down.</p>
      <label style={{ display: 'flex', gap: 8, alignItems: 'flex-start', marginTop: 12 }}><input type="checkbox" checked={urlVerified} onChange={event => setUrlVerified(event.target.checked)} />I opened the school URL and verified the HTTPS certificate, redirect, installer, administrator sign-in, and container health checks above.</label>
      {message && <p role="status" className="error">{message}</p>}
      {str(detail.status) === 'manual_deployment' && <p className="success">Manual deployment success was recorded in Central's audit history.</p>}
      {urlVerified && str(detail.status) !== 'manual_deployment' && <button className="btn" disabled={busy} style={{ marginTop: 12 }} onClick={() => void complete()}>{busy ? 'Recording…' : 'Record manual deployment success'}</button>}
    </div>
  </section>;
}
