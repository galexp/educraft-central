'use client';

import { useEffect, useState } from 'react';
import { Row, str } from '@/lib/api';

type CheckStatus = 'pending' | 'completed' | 'blocked';
export type ManualCheckRecord = Row & {
  step: string;
  status: CheckStatus;
  notes: string;
  reason?: string;
  verified_by: string;
  verified_at: string | null;
};

export type RunbookStepContent = {
  key: string;
  title: string;
  explanation: string;
  location: string;
  commands: { label: string; text: string }[];
  expected: string;
  verify: string;
  troubleshooting: string;
};

type Props = {
  number: number;
  step: RunbookStepContent;
  record: ManualCheckRecord;
  editable: boolean;
  evidenceRequired: boolean;
  onSave: (status: CheckStatus, notes: string) => Promise<void>;
};

export function ManualRunbookStep({ number, step, record, editable, evidenceRequired, onSave }: Props) {
  const [notes, setNotes] = useState(str(record.notes));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');

  useEffect(() => setNotes(str(record.notes)), [record.notes]);

  async function save(status: CheckStatus) {
    setBusy(true);
    setError('');
    try {
      await onSave(status, notes.trim());
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function copy(label: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(label);
      window.setTimeout(() => setCopied(''), 1800);
    } catch {
      setError('Could not copy. Select the command text and copy it manually.');
    }
  }

  const status = record.status || 'pending';
  return <details style={{ border: '1px solid #dce5ed', borderRadius: 8, padding: 12, margin: '12px 0' }}>
    <summary style={{ cursor: 'pointer' }}>
      <strong>Step {number}: {step.title}</strong>{' '}
      <span className={`badge ${status}`}>{status.replaceAll('_', ' ')}</span>
      {record.verified_at && <small> · Verified {new Date(record.verified_at).toLocaleString()} by {record.verified_by || 'operator'}</small>}
    </summary>
    <div style={{ paddingTop: 12 }}>
      <p>{step.explanation}</p>
      <p><strong>Run this on:</strong> {step.location}</p>
      {step.commands.map((command, index) => <div key={`${step.key}-${index}`} style={{ margin: '12px 0' }}>
        <div className="bar"><strong>{command.label}</strong><button type="button" className="btn secondary" onClick={() => void copy(command.label, command.text)}>{copied === command.label ? 'Copied' : 'Copy command'}</button></div>
        <pre style={{ overflowX: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', padding: 12, background: '#f4f7fa', borderRadius: 8 }}><code>{command.text}</code></pre>
      </div>)}
      <p><strong>Expected result:</strong> {step.expected}</p>
      <p><strong>How to verify:</strong> {step.verify}</p>
      <p><strong>If it fails:</strong> {step.troubleshooting}</p>
      {record.reason && <p className="error"><strong>Blocked:</strong> {record.reason}</p>}
      <label style={{ display: 'block', marginTop: 12 }}>
        Operator notes <small>({evidenceRequired ? 'required verification evidence; ' : 'optional; '}sanitised only, never passwords, tokens or student data)</small>
        <textarea rows={3} maxLength={2000} value={notes} onChange={event => setNotes(event.target.value)} disabled={!editable || busy} style={{ display: 'block', width: '100%', marginTop: 6 }} />
      </label>
      {editable && <div className="toolbar" style={{ marginTop: 10 }}>
        <label style={{ display: 'flex', alignItems: 'center', gap: 8 }}><input type="checkbox" checked={status === 'completed'} disabled={busy} onChange={event => void save(event.target.checked ? 'completed' : 'pending')} />I ran and verified this step</label>
        {status !== 'blocked' && <button type="button" className="btn secondary" disabled={busy} onClick={() => void save('blocked')}>Mark blocked</button>}
        <button type="button" className="btn secondary" disabled={busy} onClick={() => void save(status)}>Save notes</button>
        {status === 'blocked' && <button type="button" className="btn secondary" disabled={busy} onClick={() => void save('pending')}>Clear blocked status</button>}
      </div>}
      {error && <p className="error" role="alert">{error}</p>}
    </div>
  </details>;
}
