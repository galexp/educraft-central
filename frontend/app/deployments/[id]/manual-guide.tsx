'use client';

import { useState } from 'react';
import { post, str, Row } from '@/lib/api';
import styles from '../../dashboard.module.css';

type ManualGuideProps = {
  detail: Row;
  canManage: boolean;
  onComplete: () => void;
};

<<<<<<< HEAD
=======
function Code({ children }: { children: string }) {
  return <pre style={{ overflowX: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', padding: 12, background: '#f4f7fa', borderRadius: 8 }}><code>{children}</code></pre>;
}

>>>>>>> c0348ce (Complete manual deployment guide and SSL integration wiring)
export function ManualGuide({ detail, canManage, onComplete }: ManualGuideProps) {
  const [urlResult, setUrlResult] = useState<'idle' | 'checking' | 'passed' | 'failed'>('idle');
  const [urlMessage, setUrlMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const domain = str(detail.domain).replace(/^https?:\/\//, '').replace(/\/$/, '');
  const appImage = str(detail.app_image);
  const webImage = str(detail.web_image);
  const slug = str(detail.deployment_slug);
  const project = `educraft-school-${slug}`;
<<<<<<< HEAD
  const checkURL = `https://${domain}/`;
=======
  const url = `https://${domain}/`;
  const appContainer = `${project}-app`;
  const webContainer = `${project}-web`;
>>>>>>> c0348ce (Complete manual deployment guide and SSL integration wiring)

  async function checkSite() {
    setUrlResult('checking');
    setUrlMessage('');
    try {
<<<<<<< HEAD
      const response = await fetch(checkURL, { method: 'GET', cache: 'no-store', mode: 'cors' });
=======
      const response = await fetch(url, { method: 'GET', cache: 'no-store', mode: 'cors', redirect: 'follow' });
>>>>>>> c0348ce (Complete manual deployment guide and SSL integration wiring)
      if (!response.ok) throw new Error(`Site returned HTTP ${response.status}`);
      setUrlResult('passed');
      setUrlMessage(`HTTPS responded with HTTP ${response.status}.`);
    } catch (error) {
      setUrlResult('failed');
      setUrlMessage((error as Error).message || 'Could not reach the site from this browser.');
    }
  }

  async function complete() {
    setBusy(true);
    setUrlMessage('');
    try {
      await post(`/provisioning/${encodeURIComponent(str(detail.id))}/manual-complete`, { url_check_passed: true });
      onComplete();
    } catch (error) {
      setUrlMessage((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  if (!canManage || !['pending_approval', 'approved', 'failed', 'manual_deployment'].includes(str(detail.status))) return null;

<<<<<<< HEAD
  return <section className={styles.panel}>
    <h2>Manual deployment guide</h2>
    <p>Use your VPS deployment process for this approved school request. Keep database passwords, application keys and invitation tokens out of chat and shell history.</p>
    <ol style={{ display: 'grid', gap: 16, paddingLeft: 24 }}>
      <li><strong>Check the school domain.</strong> Confirm <code>{domain}</code> points to the VPS public IP in DNS.</li>
      <li><strong>Pull the approved immutable app and web images.</strong><pre style={{ overflowX: 'auto', padding: 12, background: '#f4f7fa', borderRadius: 8 }}><code>{`docker pull ${appImage}\ndocker pull ${webImage}`}</code></pre></li>
      <li><strong>Prepare isolated school services.</strong> Create a school-owned database and restricted user, Redis ACL, private application configuration and backups using the existing VPS procedures.</li>
      <li><strong>Start the school app and web containers.</strong> Use project <code>{project}</code>, the approved images above, the VPS private school network and the existing gateway network. Do not publish database or Redis ports.</li>
      <li><strong>Configure Nginx and trusted HTTPS.</strong> Route <code>{domain}</code> to the school web container. Verify the certificate covers the hostname and run <code>nginx -t</code> before reloading.</li>
      <li><strong>Open the school URL and finish the installer.</strong> Complete school administrator onboarding.</li>
    </ol>
    <div style={{ marginTop: 18, paddingTop: 16, borderTop: '1px solid #e5eaf0' }}>
      <h3>Test the deployment</h3>
      <p>From a browser outside the VPS, request <a href={checkURL} target="_blank" rel="noreferrer">{checkURL}</a>. Confirm the school page loads over HTTPS and the browser shows a valid certificate.</p>
      <button className="btn secondary" disabled={urlResult === 'checking'} onClick={() => void checkSite()}>{urlResult === 'checking' ? 'Checking…' : 'Check school URL'}</button>
      {urlMessage && <p role="status" className={urlResult === 'failed' ? 'error' : ''}>{urlMessage}</p>}
      {urlResult === 'passed' && <p className="success">URL check passed. Finish the installer and test administrator sign-in before recording success.</p>}
      {str(detail.status) === 'manual_deployment' && <p className="success">Manual deployment recorded as successful.</p>}
      {urlResult === 'passed' && str(detail.status) !== 'manual_deployment' && <button className="btn" disabled={busy} style={{ marginTop: 12 }} onClick={() => void complete()}>{busy ? 'Recording…' : 'Mark manual deployment successful'}</button>}
=======
  const imageCommands = `docker pull ${appImage}\ndocker pull ${webImage}\ndocker image inspect ${appImage} --format '{{.Id}}'\ndocker image inspect ${webImage} --format '{{.Id}}'`;
  const diagnostics = `docker ps --filter name=${project}\ndocker logs --tail 100 ${appContainer}\ndocker logs --tail 100 ${webContainer}\ndocker inspect ${appContainer} --format '{{json .State.Health}}'\ndocker inspect ${webContainer} --format '{{json .State.Health}}'`;

  return <section className={styles.panel}>
    <h2>Manual deployment runbook</h2>
    <p>Complete each section on the VPS using the established school deployment procedure. This guide records the approved images and checks. It does not run Docker, database, Redis or Nginx commands for you.</p>
    <p><strong>School:</strong> {str(detail.school_name)} · <strong>Domain:</strong> {domain} · <strong>Project:</strong> {project}</p>
    <ol style={{ display: 'grid', gap: 20, paddingLeft: 24 }}>
      <li><strong>Confirm the request details.</strong> Check the school name, deployment slug, target, domain, app image and web image in Configuration review. If any value is wrong, stop and correct the school request before creating resources.</li>
      <li><strong>Check DNS before changing the gateway.</strong> From your workstation, resolve the school hostname and confirm its A or AAAA record points to the VPS address. Check that ports 80 and 443 reach the existing Nginx gateway. Keep the hostname limited to the approved school domain.</li>
      <li><strong>Pull and verify the approved immutable images.</strong> Run these commands on the VPS. If either image cannot be pulled, check registry access and the VPS's read-only package credentials. Do not substitute a mutable tag.</li>
    </ol>
    <Code>{imageCommands}</Code>
    <ol start={4} style={{ display: 'grid', gap: 20, paddingLeft: 24 }}>
      <li><strong>Prepare application secrets and persistent storage.</strong> Use the VPS secret-management process to create a unique application key and database credential. Store them in a root-readable or service-owned configuration file. Do not paste secrets into the dashboard, chat, command arguments or shell history. Create a dedicated database and least-privilege database user for this school, plus a school-specific Redis ACL/key prefix. Configure backups before storing school data.</li>
      <li><strong>Create the school network and containers.</strong> Follow the VPS's existing reviewed Compose template. Use project <code>{project}</code> and the two digest-pinned images above. Keep app-to-database and Redis traffic on private networks. Only the web service should join the existing Nginx routing network. Do not publish database or Redis ports to the host or public network. Persist school uploads and database data in school-specific volumes.</li>
      <li><strong>Start the app and check health locally.</strong> Bring up the school project using the existing VPS deployment procedure. Confirm both containers are running and healthy, their mounts belong to this school, and app logs show successful database and Redis connections. Keep the host's existing services untouched if any check fails.</li>
      <li><strong>Configure the Nginx route.</strong> Add the school's virtual host through the current gateway include mechanism. Route <code>{domain}</code> to <code>{webContainer}</code> on the approved routing network. Verify the generated config names the correct hostname and upstream and uses the intended certificate paths. Run <code>nginx -t</code> before reloading. If validation fails, restore the previous config and do not reload.</li>
      <li><strong>Issue and verify trusted HTTPS.</strong> Use the VPS's established production Certbot process for <code>{domain}</code>. Confirm the certificate is trusted, unexpired and covers this exact hostname. Check that HTTP redirects to HTTPS and that the browser reports no certificate warning. The repository's certificate helper remains staging-only, so use the existing reviewed VPS certificate process.</li>
      <li><strong>Finish school installation.</strong> Open <a href={url} target="_blank" rel="noreferrer">{url}</a>. Complete the school installer and create the school administrator account using a secure one-time handoff. Confirm sign-in works and that the first page loads without application or database errors.</li>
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
      <p>The browser check below tests whether this browser can fetch the URL successfully. It cannot verify the installer, certificate details, database isolation or administrator sign-in by itself.</p>
      <button className="btn secondary" disabled={urlResult === 'checking'} onClick={() => void checkSite()}>{urlResult === 'checking' ? 'Checking…' : 'Check school URL'}</button>
      {urlMessage && <p role="status" className={urlResult === 'failed' ? 'error' : ''}>{urlMessage}</p>}
      {urlResult === 'passed' && <p className="success">The URL responded. Finish every verification above before recording the manual deployment as successful.</p>}
      {str(detail.status) === 'manual_deployment' && <p className="success">Manual deployment success was recorded in Central's audit history.</p>}
      {urlResult === 'passed' && str(detail.status) !== 'manual_deployment' && <button className="btn" disabled={busy} style={{ marginTop: 12 }} onClick={() => void complete()}>{busy ? 'Recording…' : 'Record manual deployment success'}</button>}
>>>>>>> c0348ce (Complete manual deployment guide and SSL integration wiring)
    </div>
  </section>;
}
