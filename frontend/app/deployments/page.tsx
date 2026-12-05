'use client';
import { useEffect, useState } from 'react';
import Link from 'next/link';
import { api, Row, str } from '@/lib/api';
import styles from '../dashboard.module.css';
type Gates = { eligible: boolean; blockers: {code:string; reason:string; action:string}[]; status?: string };
export default function Deployments() {
 const [jobs,setJobs]=useState<Row[]>(); const [gates,setGates]=useState<Gates>(); const [error,setError]=useState('');
 useEffect(()=>{const c=new AbortController(); const refresh=()=>Promise.all([api<Row[]>('/provisioning',{signal:c.signal}),api<Gates>('/provisioning/prerequisites',{signal:c.signal})]).then(([j,g])=>{setJobs(j);setGates(g);setError('');}).catch(e=>{if(!c.signal.aborted)setError(e.message);}); void refresh(); const timer=setInterval(refresh,15000); return ()=>{c.abort();clearInterval(timer);};},[]);
 return <div className={styles.dashboard}><section className={styles.hero}><div className={styles.heroCopy}><h1>School deployments</h1><p>Persisted deployment requests, progress and recovery history.</p><Link href="/schools">Register or manage schools</Link></div></section>
 {error&&<p className="error" role="alert">{error}</p>}
 {!jobs&&!error&&<p role="status">Loading deployments…</p>}
 {gates&&<section className={styles.panel}><h2>Deployment readiness</h2><p>{gates.eligible ? 'Deployment prerequisites passed.' : 'Resolve the outstanding prerequisites before queueing a deployment.'}</p><div className="toolbar"><span className={`badge ${gates.eligible ? "active" : "suspended"}`}>{str(gates.status || (gates.eligible ? 'ready' : 'deployment_blocked')).replaceAll('_',' ')}</span></div>{gates.blockers.map(b=><div key={b.code} style={{marginTop:14}}><strong>{b.reason}</strong><br/><small>{b.action}</small></div>)}</section>}
 {jobs&&<section className={styles.panel}><div className="bar"><h2>Deployment history</h2><span>{jobs.length} recent requests</span></div>{jobs.length===0?<p>No deployment requests. Select “Provision school infrastructure” when registering a school to create one.</p>:jobs.map(j=><article key={str(j.id)} style={{padding:'16px 0',borderTop:'1px solid #eee'}}><div className="bar"><div><h3>{str(j.school_name)} · {str(j.school_code)}</h3><p>{str(j.domain) || 'No domain'} — <span className={`badge ${str(j.status)}`}>{str(j.status).replaceAll('_',' ')}</span></p></div><Link className="btn secondary" href={`/deployments/${encodeURIComponent(str(j.id))}`}>Open details</Link></div><p>Target: {str(j.deployment_target)} · Attempts: {str(j.attempt_count || 0)} · Last activity: {str(j.updated_at) ? new Date(str(j.updated_at)).toLocaleString() : '—'}</p>{str(j.failure_message)&&<p className="error">{str(j.failure_message)}</p>}</article>)}</section>}
 </div>;
}
