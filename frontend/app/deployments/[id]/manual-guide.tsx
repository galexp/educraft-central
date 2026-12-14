'use client';

import { useState } from 'react';
import { post, str, Row } from '@/lib/api';
import styles from '../../dashboard.module.css';

type ManualGuideProps = {
  detail: Row;
  canManage: boolean;
  onComplete: () => void;
};

export function ManualGuide({ detail, canManage, onComplete }: ManualGuideProps) {
  const [urlResult, setUrlResult] = useState<'idle' | 'checking' | 'passed' | 'failed'>('idle');
  const [urlMessage, setUrlMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const domain = str(detail.domain).replace(/^https?:\/\//, '').replace(/\/$/, '');
  const appImage = str(detail.app_image);
  const webImage = str(detail.web_image);
  const slug = str(detail.deployment_slug);
  const project = `educraft-school-${slug}`;
  const checkURL = `https://${domain}/`;

  async function checkSite() {
    setUrlResult('checking');
    setUrlMessage('');
    try {
      const response = await fetch(checkURL, { method: 'GET', cache: 'no-store', mode: 'cors' });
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
    </div>
  </section>;
}
