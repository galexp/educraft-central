'use client';

import { use, useEffect, useState } from 'react';
import Link from 'next/link';
import { InstallationInvitation } from '@/components/InstallationInvitation';
import { ManualGuide } from './manual-guide';
import { useOperatorRole } from '@/components/Shell';
import { api, post, Row, str } from '@/lib/api';
import styles from '../../dashboard.module.css';
import modalStyles from '../deployments.module.css';

type Detail = Row & { steps: Row[]; progress: { completed: number; total: number; percent: number }; configuration: Row };
type Audit = { items: Row[]; pagination: { total: number } };
type Readiness = { eligible: boolean; blockers: { code: string; reason: string; action: string }[] };
const actionLabels = { approve: 'Approve deployment', queue: 'Queue deployment', retry: 'Retry deployment' };
type Action = keyof typeof actionLabels;
const pageSize = 10;

export default function DeploymentDetail({ params }: { params: Promise<{ id: string }> }) {
  const { id } = use(params);
  const path = `/provisioning/${encodeURIComponent(id)}`;
  const canManage = ['owner', 'admin'].includes(useOperatorRole());
  const [detail, setDetail] = useState<Detail>();
  const [audit, setAudit] = useState<Audit>();
  const [readiness, setReadiness] = useState<Readiness>();
  const [auditOffset, setAuditOffset] = useState(0);
  const [refresh, setRefresh] = useState(0);
  const [confirmAction, setConfirmAction] = useState<Action>();
  const [loadError, setLoadError] = useState('');
  const [actionError, setActionError] = useState('');
  const [busy, setBusy] = useState(false);
  const status = str(detail?.status);
  const action: Action | undefined = status === 'pending_approval' ? 'approve' : status === 'approved' ? 'queue' : status === 'failed' ? 'retry' : undefined;

  useEffect(() => {
    const controller = new AbortController();
    const options = { signal: controller.signal };
    let timer: ReturnType<typeof setTimeout>;

    async function load() {
      try {
        const [job, events, gates] = await Promise.all([
          api<Detail>(path, options),
          api<Audit>(`${path}/audit?limit=${pageSize}&offset=${auditOffset}`, options),
          api<Readiness>('/provisioning/prerequisites', options),
        ]);
        if (controller.signal.aborted) return;
        setDetail(job);
        setAudit(events);
        setReadiness(gates);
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

  async function submit(kind: Action) {
    setConfirmAction(undefined);
    setBusy(true);
    setActionError('');
    try {
      await post(`${path}/${kind}`, {});
      setDetail(current => current && { ...current, status: kind === 'approve' ? 'approved' : 'queued' });
      setAuditOffset(0);
      setRefresh(value => value + 1);
    } catch (err) {
      setActionError((err as Error).message);
      setRefresh(value => value + 1);
    } finally {
      setBusy(false);
    }
  }

  const blocked = readiness?.eligible !== true;
  const auditTotal = audit?.pagination.total ?? 0;
  return <div className={styles.dashboard}>
    <Link href="/deployments">← Deployments</Link>
    {(loadError || actionError) && <p className="error" role="alert">{actionError || loadError}</p>}
    {!detail && !loadError && <p role="status">Loading deployment…</p>}
    {detail && <>
      <div className="bar">
        <div>
          <h1 className="top-title">{str(detail.school_name)} deployment</h1>
          <p className="subtitle">{str(detail.domain)} · <span className={`badge ${status}`}>{status.replaceAll('_', ' ')}</span></p>
        </div>
        {canManage && action && <button className="btn" disabled={busy || (action !== 'approve' && blocked)} onClick={() => setConfirmAction(action)}>{actionLabels[action]}</button>}
      </div>
      {readiness && !readiness.eligible && <section className={styles.panel}>
        <h2>Live deployment blocked</h2>
        <ul>{readiness.blockers.map(blocker => <li key={blocker.code}>{blocker.reason} {blocker.action}</li>)}</ul>
      </section>}
      <section className={styles.panel}>
        <h2>Progress</h2>
        {str(detail.failure_message) && <p className="error">{str(detail.failure_message)}</p>}
        <p>{detail.progress.completed} of {detail.progress.total} stages completed ({detail.progress.percent}%).</p>
        <div style={{ display: 'grid', gap: 10, marginTop: 16 }}>{detail.steps.map(step => <div key={str(step.step)} className="bar">
          <span><strong>{str(step.step).replaceAll('_', ' ')}</strong>{str(step.message) && <small style={{ display: 'block' }}>{str(step.message)}</small>}</span>
          <span className={`badge ${str(step.status)}`}>{str(step.status).replaceAll('_', ' ')}</span>
        </div>)}</div>
        {status === 'awaiting_installation' && <div className="toolbar">
          <p>Waiting for the school administrator to complete installation.</p>
          {canManage && <InstallationInvitation schoolId={str(detail.school_id)} />}
        </div>}
      </section>
      <ManualGuide detail={detail} canManage={canManage} onComplete={() => {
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
    {confirmAction && <div className={modalStyles.backdrop} role="presentation">
      <div className={modalStyles.modal} role="dialog" aria-modal="true" aria-labelledby="deployment-confirm-title">
        <h2 id="deployment-confirm-title">{actionLabels[confirmAction]}?</h2>
        <p>This action is recorded in the deployment audit trail.</p>
        <div className={modalStyles.modalActions}>
          <button className="btn secondary" onClick={() => setConfirmAction(undefined)}>Cancel</button>
          <button className="btn" disabled={busy || action !== confirmAction || (confirmAction !== 'approve' && blocked)} onClick={() => void submit(confirmAction)}>Confirm</button>
        </div>
      </div>
    </div>}
  </div>;
}
