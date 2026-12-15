'use client';

import { use, useEffect, useState } from 'react';
import Link from 'next/link';
import { InstallationInvitation } from '@/components/InstallationInvitation';
import { ManualGuide } from './manual-guide';
import { useOperatorRole } from '@/components/Shell';
import { api, Row, str } from '@/lib/api';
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
        <h2>Deployment status</h2>
        {str(detail.failure_message) && <p className="error">{str(detail.failure_message)}</p>}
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
  </div>;
}
