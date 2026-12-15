'use client';

import { use, useEffect, useState } from 'react';
import Link from 'next/link';
import { InstallationInvitation } from '@/components/InstallationInvitation';
import { ManualGuide } from './manual-guide';
import { useOperatorRole } from '@/components/Shell';
import { api, post, Row, str } from '@/lib/api';
import styles from '../../dashboard.module.css';

type Detail = Row & { configuration: Row };
type Audit = { items: Row[]; pagination: { total: number } };
const pageSize = 10;

export default function DeploymentDetail({ params }: { params: Promise<{ id: string }> }) {
  const { id } = use(params);
  const path = `/provisioning/${encodeURIComponent(id)}`;
  const canManage = ['owner', 'admin'].includes(useOperatorRole());
  const [detail, setDetail] = useState<Detail>();
  const [audit, setAudit] = useState<Audit>();
  const [auditOffset, setAuditOffset] = useState(0);
  const [refresh, setRefresh] = useState(0);
  const [loadError, setLoadError] = useState('');
  const [approvalBusy, setApprovalBusy] = useState(false);
  const [approvalError, setApprovalError] = useState('');
  const [alignBusy, setAlignBusy] = useState(false);
  const [alignError, setAlignError] = useState('');
  const [alignMessage, setAlignMessage] = useState('');
  const status = str(detail?.status);

  useEffect(() => {
    const controller = new AbortController();
    const options = { signal: controller.signal };
    let timer: ReturnType<typeof setTimeout>;

    async function load() {
      try {
        const [job, events] = await Promise.all([
          api<Detail>(path, options),
          api<Audit>(`${path}/audit?limit=${pageSize}&offset=${auditOffset}`, options),
        ]);
        if (controller.signal.aborted) return;
        setDetail(job);
        setAudit(events);
        setLoadError('');
      } catch (err) {
        if (!controller.signal.aborted) setLoadError((err as Error).message);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(load, 15000);
      }
    }

    void load();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, auditOffset, refresh]);

  const auditTotal = audit?.pagination.total ?? 0;
  const configuration = (detail?.configuration || {}) as Row;
  const imageRefsNeedAlignment = Boolean(
    str(detail?.app_image) !== str(configuration.shared_runtime_app_image) ||
    str(detail?.web_image) !== str(configuration.shared_runtime_web_image),
  );
  async function approve() {
    setApprovalBusy(true);
    setApprovalError('');
    try {
      await post(`/provisioning/${encodeURIComponent(id)}/approve`, {});
      setRefresh(value => value + 1);
    } catch (error) {
      setApprovalError((error as Error).message);
    } finally {
      setApprovalBusy(false);
    }
  }

  async function alignToSharedRuntime() {
    setAlignBusy(true);
    setAlignError('');
    setAlignMessage('');
    try {
      const result = await post(`/provisioning/${encodeURIComponent(id)}/align-shared-runtime`, {});
      setAlignMessage(result.already_aligned ? 'This request already uses the configured shared runtime image references.' : 'Image references now match the configured shared runtime. Previous verification was reset; approve the request again to continue.');
      setRefresh(value => value + 1);
    } catch (error) {
      setAlignError((error as Error).message);
    } finally {
      setAlignBusy(false);
    }
  }

  return <div className={styles.dashboard}>
    <Link href="/deployments">← Deployments</Link>
    {loadError && <p className="error" role="alert">{loadError}</p>}
    {!detail && !loadError && <p role="status">Loading deployment…</p>}
    {detail && <>
      <div className="bar">
        <div>
          <h1 className="top-title">{str(detail.school_name)} deployment</h1>
          <p className="subtitle">{str(detail.domain)} · <span className={`badge ${status}`}>{status.replaceAll('_', ' ')}</span></p>
        </div>
      </div>
      <section className={styles.panel}>
        <h2>Deployment summary</h2>
        <p>School onboarding uses the existing shared runtime; this record does not request a new app or web container.</p>
        <div className="form">{[
          ['School', str(detail.school_name)],
          ['School identifier', str(configuration.tenant_identifier || detail.deployment_slug)],
          ['Domain', str(detail.domain)],
          ['Deployment status', status.replaceAll('_', ' ')],
          ['Target environment', str(detail.deployment_target)],
          ['Shared runtime', str(configuration.shared_runtime_identifier)],
          ['Runtime Compose file', str(configuration.shared_runtime_compose)],
          ['Approved release version', str(configuration.release_version)],
          ['Release Git commit', str(configuration.release_commit)],
          ['Configured shared runtime app image', str(configuration.shared_runtime_app_image)],
          ['Configured shared runtime web image', str(configuration.shared_runtime_web_image)],
          ['App image digest', str(configuration.app_image || detail.app_image)],
          ['Web image digest', str(configuration.web_image || detail.web_image)],
          ['Created', str(detail.created_at) ? new Date(str(detail.created_at)).toLocaleString() : '—'],
          ['Last updated', str(detail.updated_at) ? new Date(str(detail.updated_at)).toLocaleString() : '—'],
          ['Administrator responsible', str(detail.requested_by_name) || 'Not recorded'],
          ['Approved by', str(detail.approved_by_name) || 'Not approved'],
        ].map(([label, value]) => <div className="field" key={label}><span>{label}</span><strong style={{ overflowWrap: 'anywhere' }}>{value || 'Not configured'}</strong></div>)}</div>
      </section>
      <section className={styles.panel}>
        <h2>Shared runtime warning</h2>
        <p>All schools share this Laravel, web and Nginx runtime. A release upgrade can affect every school using it. Onboarding this school should only add tenant, domain, database and isolation configuration; it must not redeploy the shared runtime.</p>
        <p>New manual school requests inherit the shared runtime image references configured in Central. Compare these with the running containers before continuing. A shared runtime upgrade affects every school using it.</p>
      </section>
      <section className={styles.panel}>
        <h2>Deployment status</h2>
        {str(detail.failure_message) && <p className="error">{str(detail.failure_message)}</p>}
        {approvalError && <p className="error" role="alert">{approvalError}</p>}
        {alignError && <p className="error" role="alert">{alignError}</p>}
        {alignMessage && <p className="success" role="status">{alignMessage}</p>}
        {status === 'pending_approval' && <div className="toolbar"><p>This manual deployment request needs administrator approval before checklist steps can be verified.</p>{canManage && <button type="button" className="btn" disabled={approvalBusy} onClick={() => void approve()}>{approvalBusy ? 'Approving…' : 'Approve manual deployment'}</button>}</div>}
        {canManage && imageRefsNeedAlignment && ['pending_approval', 'approved', 'failed'].includes(status) && <div style={{ marginTop: 12 }}><p>This request’s image references may come from an older provisioner allowlist. Aligning them clears approval, resets checklist verification and requires fresh approval.</p><button type="button" className="btn secondary" disabled={alignBusy} onClick={() => void alignToSharedRuntime()}>{alignBusy ? 'Updating release…' : 'Align images to shared runtime'}</button></div>}
        {str(detail.approved_by_name) && <p>Approved by {str(detail.approved_by_name)}.</p>}
        {status === 'manual_deployment' ? <>
          <p><span className={`badge ${status}`}>Manual deployment recorded</span></p>
          <p>The manual VPS deployment was recorded after the school URL check passed. Review the audit activity below for the completion record.</p>
        </> : status === 'active' ? <>
          <p><span className={`badge ${status}`}>Active</span></p>
          <p>The school is active.</p>
        </> : status === 'awaiting_installation' ? <>
          <p><span className={`badge ${status}`}>Awaiting installation</span></p>
          <p>Waiting for the school administrator to complete installation.</p>
        </> : <>
          <p><span className={`badge ${status}`}>{status.replaceAll('_', ' ')}</span></p>
          <p>This deployment uses the manual VPS runbook below. The dashboard does not receive automatic provisioner stage updates; follow the checklist and record success after the site is live and verified.</p>
        </>}
        {status === 'awaiting_installation' && <div className="toolbar">
          {canManage && <InstallationInvitation schoolId={str(detail.school_id)} />}
        </div>}
      </section>
      <ManualGuide detail={detail} canManage={canManage} checksRevision={refresh} onChecksChanged={() => setRefresh(value => value + 1)} onComplete={() => {
        setDetail(current => current && { ...current, status: 'manual_deployment', failure_message: '' });
        setRefresh(value => value + 1);
      }} />
      <section className={styles.panel}>
        <h2>Configuration review</h2>
        <div className="form">{Object.entries(detail.configuration).map(([key, value]) => <div className="field" key={key}>
          <span>{key.replaceAll('_', ' ')}</span><strong>{str(value) || '—'}</strong>
        </div>)}</div>
      </section>
      {audit && <section className={styles.panel}>
        <div className="bar"><h2>Audit activity</h2><span>{auditTotal} events</span></div>
        {audit.items.length === 0 ? <p>No audit activity recorded on this page.</p> : audit.items.map(event => <article key={str(event.id)} style={{ padding: '12px 0', borderTop: '1px solid #eee' }}>
          <strong>{str(event.action)}</strong>
          <small style={{ display: 'block' }}>{str(event.actor_name) || 'System'} · {str(event.created_at) ? new Date(str(event.created_at)).toLocaleString() : '—'}</small>
        </article>)}
        {auditTotal > pageSize && <div className="toolbar">
          <button className="btn secondary" disabled={auditOffset === 0} onClick={() => setAuditOffset(Math.max(0, auditOffset - pageSize))}>Previous</button>
          <button className="btn secondary" disabled={auditOffset + pageSize >= auditTotal} onClick={() => setAuditOffset(auditOffset + pageSize)}>Next</button>
        </div>}
      </section>}
    </>}
  </div>;
}
