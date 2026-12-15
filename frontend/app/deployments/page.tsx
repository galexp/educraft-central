'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { api, Row, str } from '@/lib/api';
import styles from '../dashboard.module.css';

export default function Deployments() {
  const [jobs, setJobs] = useState<Row[]>();
  const [error, setError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    const refresh = () => api<Row[]>('/provisioning', { signal: controller.signal })
      .then(rows => { setJobs(rows); setError(''); })
      .catch(err => { if (!controller.signal.aborted) setError((err as Error).message); });
    void refresh();
    const timer = setInterval(refresh, 15000);
    return () => { controller.abort(); clearInterval(timer); };
  }, []);

  return <div className={styles.dashboard}>
    <section className={styles.hero}>
      <div className={styles.heroCopy}>
        <h1>School deployments</h1>
        <p>Use one shared Laravel/web/Nginx runtime with a separate database and school-scoped storage, Redis, queues and credentials for each school. Follow each school's runbook and verify tenant isolation before recording success.</p>
        <Link href="/schools">Register or manage schools</Link>
      </div>
    </section>

    <section className={styles.panel}>
      <h2>Manual deployment process</h2>
      <p>Automatic provisioning is not used for this workflow. The readiness gates for the automatic provisioner do not apply here.</p>
      <ol style={{ display: 'grid', gap: 12, paddingLeft: 24 }}>
        <li>In <Link href="/schools">Schools</Link>, register the school and select <strong>Create manual deployment request</strong>.</li>
        <li>Open its deployment request from the link shown after registration, or from Deployment history below.</li>
        <li>Follow the school-specific runbook. It provides VPS commands and expected results for DNS, image digests, containers, database and Redis connections, Nginx, HTTPS and school installation.</li>
        <li>After you verify the live site and administrator sign-in, confirm the checks in the runbook and record manual deployment success.</li>
      </ol>
    </section>

    {error && <p className="error" role="alert">{error}</p>}
    {!jobs && !error && <p role="status">Loading deployment history…</p>}
    {jobs && <section className={styles.panel}>
      <div className="bar"><h2>Deployment history</h2><span>{jobs.length} recent requests</span></div>
      {jobs.length === 0 ? <p>No deployment requests yet. Register a school and select “Create manual deployment request” to start.</p> : jobs.map(job => <article key={str(job.id)} style={{ padding: '16px 0', borderTop: '1px solid #eee' }}>
        <div className="bar">
          <div>
            <h3>{str(job.school_name)} · {str(job.school_code)}</h3>
            <p>{str(job.domain) || 'No domain'} — <span className={`badge ${str(job.status)}`}>{str(job.status).replaceAll('_', ' ')}</span></p>
          </div>
          <Link className="btn secondary" href={`/deployments/${encodeURIComponent(str(job.id))}`}>Open manual runbook</Link>
        </div>
        <p>Target: {str(job.deployment_target)} · Last activity: {str(job.updated_at) ? new Date(str(job.updated_at)).toLocaleString() : '—'}</p>
        {str(job.failure_message) && <p className="error">{str(job.failure_message)}</p>}
      </article>)}
    </section>}
  </div>;
}
