'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useOperatorRole } from '@/components/Shell';
import { Crud } from '@/components/Crud';
import { patch, str, Row } from '@/lib/api';
import records from '@/components/Records.module.css';
import { InstallationInvitation } from '@/components/InstallationInvitation';

export default function Schools() {
  const router = useRouter();
  const role = useOperatorRole();
  const canManage = ['owner', 'admin'].includes(role);
  const canViewDeployments = canManage || role === 'support';
  return <section className={records.records}><Crud canCreate={canManage} onCreated={result => {
    if (result.provisioning_id) router.push(`/deployments/${encodeURIComponent(str(result.provisioning_id))}`);
  }} title="Schools" subtitle="Manage school accounts and registration. Create a manual deployment request when you are ready to deploy a school on the VPS." path="/schools" cols={[{ key: 'code', label: 'Generated code' }, { key: 'name', label: 'School' }, { key: 'contact_email', label: 'Contact email' }, { key: 'domain', label: 'Domain' }, { key: 'status', label: 'Status', format: 'status' }, { key: 'provisioning_status', label: 'Deployment status', format: 'status' }, { key: 'provisioning_failure', label: 'Deployment note' }]} fields={[{ name: 'name', label: 'School name', required: true }, { name: 'contact_name', label: 'Contact name' }, { name: 'contact_email', label: 'Public school email', type: 'email' }, { name: 'contact_phone', label: 'Telephone' }, { name: 'address', label: 'Address', type: 'textarea' }, { name: 'website', label: 'Website' }, { name: 'domain', label: 'School domain', required: true }, { name: 'hosting', label: 'Hosting', type: 'select', required: true, defaultValue: 'self_hosted', options: [{ value: 'self_hosted', label: 'Self-hosted' }, { value: 'techknights', label: 'TechKnights-hosted' }] }, { name: 'provision_infrastructure', label: 'Create manual deployment request', type: 'checkbox' }, { name: 'deployment_slug', label: 'Deployment slug' }, { name: 'notes', label: 'Notes', type: 'textarea' }]} afterCreate={canViewDeployments ? (row: Row, reload) => <div className="toolbar">{row.provisioning_id ? <Link className="btn secondary" href={`/deployments/${encodeURIComponent(str(row.provisioning_id))}`}>Open manual runbook</Link> : null}{canManage && <><select title="Change school status" value="" onChange={async event => { const nextStatus = event.target.value; if (!nextStatus) return; if (!window.confirm(`Change this school status to ${nextStatus}?`)) return; try { await patch('/schools/status', { id: row.id, status: nextStatus }); reload(); } catch (err) { alert((err as Error).message); } }}>{['suspended', 'archived'].map(status => <option key={status} value={status}>{status}</option>)}<option value="">Change status…</option></select><InstallationInvitation schoolId={str(row.id)} /></>}</div> : undefined} /></section>;
}
