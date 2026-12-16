'use client';

import { useEffect, useMemo, useState } from 'react';
import { api, patch, post, Row, str } from '@/lib/api';
import { ManualCheckRecord, ManualRunbookStep, RunbookStepContent } from '@/components/ManualRunbookStep';
import { buildFollowingGetCheck, buildHttpStatusCheck, buildRuntimeUpgradeCommand, deploymentHostname, deploymentVariables, recoveryGuidance } from '@/lib/manual-runbook.mjs';
import styles from '../../dashboard.module.css';

type ManualGuideProps = {
  detail: Row;
  canManage: boolean;
  checksRevision: number;
  onComplete: () => void;
  onChecksChanged: () => void;
};

type ChecksResponse = { items: ManualCheckRecord[]; total: number };
type CheckStatus = 'pending' | 'completed' | 'blocked';

function Code({ children }: { children: string }) {
  const [copied, setCopied] = useState(false);
  async function copy() {
    try {
      await navigator.clipboard.writeText(children);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      setCopied(false);
    }
  }
  return <div style={{ margin: '10px 0' }}>
    <div className="bar"><small>Shell setup</small><button type="button" className="btn secondary" onClick={() => void copy()}>{copied ? 'Copied' : 'Copy command'}</button></div>
    <pre style={{ overflowX: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', padding: 12, background: '#f4f7fa', borderRadius: 8 }}><code>{children}</code></pre>
  </div>;
}

function command(label: string, text: string) {
  return { label, text };
}

export function ManualGuide({ detail, canManage, checksRevision, onComplete, onChecksChanged }: ManualGuideProps) {
  const [records, setRecords] = useState<Record<string, ManualCheckRecord>>({});
  const [loadError, setLoadError] = useState('');
  const [message, setMessage] = useState('');
  const [busy, setBusy] = useState(false);
  const rawDomain = str(detail.domain);
  const domain = deploymentHostname(rawDomain);
  const slug = str(detail.deployment_slug);
  const schoolName = str(detail.school_name);
  const config = (detail.configuration || {}) as Row;
  const runtimeId = str(config.shared_runtime_identifier) || 'educraft360-shared';
  const composePath = str(config.shared_runtime_compose);
  const appContainer = str(config.shared_app_container);
  const webContainer = str(config.shared_web_container);
  const gatewayContainer = str(config.gateway_container);
  const appImage = str(config.app_image || detail.app_image);
  const webImage = str(config.web_image || detail.web_image);
  const setup = deploymentVariables({ SCHOOL_SLUG: slug, DOMAIN: domain, PROJECT: runtimeId, COMPOSE: composePath, SHARED_APP_CONTAINER: appContainer, SHARED_WEB_CONTAINER: webContainer, GATEWAY_CONTAINER: gatewayContainer, APP_IMAGE: appImage, WEB_IMAGE: webImage });
  const steps: RunbookStepContent[] = useMemo(() => [
    {
      key: 'setup', title: 'Set school-specific variables', location: 'VPS, in the same galexp shell session used for the VPS commands',
      explanation: 'These values are generated from this deployment record and the configured shared runtime. Keep this shell session open; variables are not automatically exported to other sessions or workstations.',
      commands: [command('Set non-secret school and runtime values', setup)],
      expected: `SCHOOL_SLUG=${slug}, DOMAIN=${domain}, the shared runtime identifier and Compose path, and the app/web digests match this deployment summary.`,
      verify: 'Run `printf` for non-secret variables only, or visually compare each assignment with the Deployment summary. Never print credentials or application environment values.',
      troubleshooting: 'If any value is missing or points to a school-specific app/web project, stop and correct the deployment record or shared-runtime configuration before running later steps.'
    },
    {
      key: 'runtime', title: 'Verify the shared runtime and approved release', location: 'VPS, SSH user galexp',
      explanation: `All schools use the same Laravel and web containers. This onboarding must not recreate or upgrade them. The release references below come from this deployment record; confirm its version and commit against the approved release manifest.`,
      commands: [command('Compose and service status', `docker compose -p "$PROJECT" -f "$COMPOSE" config --quiet && echo 'Compose configuration: valid'\ndocker compose -p "$PROJECT" -f "$COMPOSE" ps\ndocker inspect "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER" --format '{{.Name}} image={{.Config.Image}} state={{.State.Status}}'`), command('Exact approved image references and release labels', `RUNNING_APP_IMAGE=$(docker inspect "$SHARED_APP_CONTAINER" --format '{{.Config.Image}}') || exit 1\nRUNNING_WEB_IMAGE=$(docker inspect "$SHARED_WEB_CONTAINER" --format '{{.Config.Image}}') || exit 1\nprintf 'Running app: %s\\nApproved app: %s\\nRunning web: %s\\nApproved web: %s\\n' "$RUNNING_APP_IMAGE" "$APP_IMAGE" "$RUNNING_WEB_IMAGE" "$WEB_IMAGE"\ntest "$RUNNING_APP_IMAGE" = "$APP_IMAGE" && test "$RUNNING_WEB_IMAGE" = "$WEB_IMAGE" || { echo 'Running image reference does not match the approved deployment images' >&2; exit 1; }\nfor CONTAINER in "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER"; do\n  IMAGE_ID=$(docker inspect "$CONTAINER" --format '{{.Image}}') || exit 1\n  docker image inspect "$IMAGE_ID" --format '{{index .Config.Labels "org.opencontainers.image.version"}} {{index .Config.Labels "org.opencontainers.image.revision"}}'\ndone`) ],
      expected: 'Compose validation succeeds; both shared services are running; their configured image references match this deployment’s approved manifest. The OCI labels report the approved version and commit.',
      verify: 'Compare exact app/web digest references, version and commit with the approved release manifest. If the shared runtime already matches, continue onboarding without recreating containers.',
      troubleshooting: 'If Compose validation fails, stop. If the running digest or revision differs from the approved manifest, treat that as a shared-runtime release task and use the separate upgrade procedure below. Do not fix it by creating school-specific containers.'
    },
    {
      key: 'dns', title: 'Verify DNS and HTTP reachability', location: 'Workstation; listener check on VPS',
      explanation: `The school hostname ${domain} must resolve to the VPS. An HTTP response alone does not prove DNS points to the correct address; compare it with the VPS public IP.`,
      commands: [command('Workstation DNS and HTTP', `dig +short A "$DOMAIN"\ndig +short AAAA "$DOMAIN"\ncurl -sSI --connect-timeout 5 --max-time 15 "http://$DOMAIN/"`), command('VPS gateway listeners', `ss -ltn | grep -E ':(80|443)[[:space:]]'`)],
      expected: 'A resolves to the VPS public IP. If AAAA exists, IPv6 is configured and reachable. HTTP reaches the gateway (a default response is acceptable before the host route is added). VPS listeners include ports 80 and 443.',
      verify: 'Compare A/AAAA results with the hosting provider’s assigned addresses. From a network outside the VPS, confirm curl receives a response rather than a timeout or refused connection.',
      troubleshooting: 'Correct DNS before changing Nginx. Remove or fix an unusable AAAA record. Check provider firewall rules and gateway listeners if curl times out.'
    },
    {
      key: 'gateway', title: 'Verify the shared Nginx gateway', location: 'VPS, read-only Docker commands',
      explanation: `The existing Docker gateway is ${gatewayContainer}. Inspect the effective configuration for this hostname and confirm it points to the established shared web/app upstream, not a school-specific alias.`,
      commands: [command('Validate and inspect effective configuration', `docker exec "$GATEWAY_CONTAINER" nginx -t\ndocker exec "$GATEWAY_CONTAINER" nginx -T 2>&1 | grep -n -C 8 -F "$DOMAIN"`)],
      expected: 'nginx -t reports syntax is ok and test is successful. The matching server block and upstream are visible and refer to the existing shared runtime.',
      verify: 'Check the entire matching server block, its proxy target, and certificate paths. A grep match alone does not prove correct tenant mapping. This step does not reload Nginx.',
      troubleshooting: 'Do not overwrite existing server blocks or certificates for other schools, Great Blessings or Central. If the config test fails, leave the gateway running and ask the VPS operator to restore the last known-good configuration.'
    },
    {
      key: 'https', title: 'Verify HTTPS and certificate coverage', location: 'Workstation',
      explanation: 'Use the existing production Certbot process for new hostnames. The Central repository certificate helper is staging-only. Do not request a new certificate until DNS and the HTTP-01 route are confirmed.',
      commands: [command('HTTP redirect and browser-style HTTPS GET', `${buildHttpStatusCheck('http://$DOMAIN/', 'HTTP redirect')}\n${buildFollowingGetCheck('https://$DOMAIN/', 'HTTPS GET')}`), command('Certificate hostname and trust validation', `printf '\\n' | openssl s_client -connect "$DOMAIN:443" -servername "$DOMAIN" -verify_return_error 2>&1 | grep -E 'Verify return code: 0|Verification: OK'`)],
      expected: 'The HTTP GET reports a redirect to HTTPS. The HTTPS GET follows redirects and reports its final URL and status (for example, /install returns 200 while setup is pending). OpenSSL reports verification return code 0 for the requested hostname.',
      verify: 'Open the address in a browser and confirm the certificate names this domain and has no trust warning. Never use curl -k or disable certificate validation.',
      troubleshooting: 'If TLS fails, keep the school marked blocked. Verify DNS, challenge routing, certificate SAN/expiry and Nginx certificate paths using the existing production procedure.'
    },
    {
      key: 'tenant_mapping', title: 'Verify domain-to-tenant mapping', location: 'Laravel application’s documented admin diagnostic',
      explanation: `The domain must resolve to school identifier ${slug}. The Central repository does not contain the Laravel tenant resolver, so no Artisan command or endpoint is assumed.`,
      commands: [],
      expected: `The deployed app’s documented diagnostic reports hostname ${domain} mapped to tenant ${slug}.`,
      verify: 'Record the diagnostic name and sanitised result in operator notes. Confirm the resolver uses the request Host securely and cannot be overridden by untrusted headers.',
      troubleshooting: 'BLOCKED until the Laravel release documents and implements tenant mapping. Do not infer success from the Central school record or a 200 homepage response.'
    },
    {
      key: 'database', title: 'Create and verify the school database', location: 'VPS using the approved MySQL administrator process and school installer',
      explanation: 'Use the school-specific database name and restricted account supplied by the approved provisioning plan. Do not derive names or credentials from the slug. The installer is responsible for validating the configuration and applying initial migrations.',
      commands: [command('Check installer route without submitting changes', `curl -fsS -o /dev/null -w 'Installer HTTP %{http_code}\\n' "https://$DOMAIN/install"\ncurl -fsS -o /dev/null -w 'Database pre-requisite endpoint HTTP %{http_code}\\n' "https://$DOMAIN/api/install/pre-requisite"`)],
      expected: 'Installer routes respond. The app selects the database assigned to this tenant, and a least-privilege account can access that database only.',
      verify: 'Complete installation in the browser only after tenant mapping is verified. Confirm the selected database identity with the Laravel app’s documented diagnostic. Never paste database passwords into Central.',
      troubleshooting: 'On connection failure, check database host reachability, grants and secret delivery. Do not run migrate:fresh, db:wipe or destructive migrations. Preserve other schools’ databases.'
    },
    {
      key: 'storage', title: 'Verify school-specific storage isolation', location: 'Laravel documented diagnostics and non-production test schools',
      explanation: 'Each tenant must have a dedicated storage path or namespace, with application permissions limited to the intended school. Shared runtime does not mean shared school files.',
      commands: [command('Inspect shared runtime mounts (metadata only)', `docker inspect "$SHARED_APP_CONTAINER" --format '{{range .Mounts}}{{.Source}} -> {{.Destination}} ({{.RW}}){{println}}{{end}}`) ],
      expected: 'The runtime has the required storage mount, and the application maps each school to a separate protected path or namespace.',
      verify: 'Use documented app diagnostics and two non-production schools to prove one tenant cannot list, read, overwrite or delete the other tenant’s files.',
      troubleshooting: 'BLOCKED if storage mapping or negative cross-tenant tests are undocumented. Do not test with real student files or alter existing school storage.'
    },
    {
      key: 'redis_queue', title: 'Verify Redis, cache and queue isolation', location: 'VPS Redis ACL check and Laravel documented diagnostics',
      explanation: 'The Redis server is shared, while ACL access, key prefixes, queue names, workers and scheduled tasks must remain tenant-scoped.',
      commands: [command('Authenticated Redis ping (credentials entered at prompt)', `read -r -p 'School Redis host: ' REDIS_HOST\nread -r -p 'School Redis port: ' REDIS_PORT\nread -r -p 'School Redis ACL username: ' REDIS_USER\nredis-cli -h "$REDIS_HOST" -p "$REDIS_PORT" --user "$REDIS_USER" --askpass PING`) ],
      expected: 'The restricted school account returns PONG. Application diagnostics show tenant-specific cache keys, queue routing and scheduled task context.',
      verify: 'A ping proves authentication only. Use non-production jobs and cache markers to demonstrate school A cannot read or process school B’s keys/jobs.',
      troubleshooting: 'BLOCKED if the runtime uses a shared unscoped cache or queue. Do not flush Redis or restart shared workers to test a school.'
    },
    {
      key: 'ai_credentials', title: 'Verify school-specific AI credentials', location: 'Laravel documented credential and permission diagnostics',
      explanation: 'AI integrations may share a gateway, but credentials, rate limits, data permissions and audit attribution must resolve to the school tenant.',
      commands: [],
      expected: 'A test request uses the selected school’s approved credential and permissions, with no credential value exposed in logs or Central.',
      verify: 'Use a non-production test account and inspect sanitised provider/audit metadata. Do not print or paste API keys.',
      troubleshooting: 'BLOCKED until credential selection and tenant-specific permissions are documented and negative cross-school checks pass.'
    },
    {
      key: 'isolation', title: 'Run cross-school negative isolation tests', location: 'Non-production environment only',
      explanation: 'Use two test schools with different domains, users and records. Verify database selection, authorization, storage, cache, Redis, queue jobs, scheduled tasks and AI credential attribution across both tenants.',
      commands: [],
      expected: 'Attempts by school A to read or modify school B data fail, and vice versa. Each school’s own workflows continue to work.',
      verify: 'Attach sanitised test case identifiers and results to operator notes. The Laravel application owner must provide the test procedure and confirm it covers every boundary; a homepage 200 or Redis PONG is not isolation evidence.',
      troubleshooting: 'This check starts BLOCKED because Central has no evidence that the external Laravel release supports multi-school isolation. Do not clear the block without documented passing tests and owner approval.'
    },
    {
      key: 'installer', title: 'Complete installer-driven setup', location: 'Administrator browser',
      explanation: 'The existing installer performs school setup through its documented API: POST /api/install, GET /api/install/approval, POST /api/install/authorize, POST /api/install/invitation, GET /api/install/pre-requisite, POST /api/install/validate/database, POST /api/install/validate/admin and POST /api/install/validate/school. First verify tenant mapping so installation cannot write to a default or another school database. Submit these POST requests through the installer UI; do not curl them manually.',
      commands: [command('Read-only HTTP route checks', `curl -fsS -o /dev/null -w 'Install page HTTP %{http_code}\\n' "https://$DOMAIN/install"\ncurl -fsS -o /dev/null -w 'Pre-requisite HTTP %{http_code}\\n' "https://$DOMAIN/api/install/pre-requisite"`)],
      expected: 'The install page loads for this domain. In the browser, the installation API validates this school’s database and administrator inputs, then completes migrations for this school only.',
      verify: 'Complete the installer in a browser and confirm the resulting school identity and database with documented Laravel diagnostics.',
      troubleshooting: 'If the installer fails, preserve its sanitised error and shared app logs. Do not manually run migrate:fresh, db:wipe or generic migrations.'
    },
    {
      key: 'administrator_login', title: 'Verify administrator sign-in and school identity', location: 'Administrator browser',
      explanation: 'Create the school administrator through the installer’s secure flow. Verify the page header, school name and available data all belong to this school.',
      commands: [],
      expected: 'The administrator can sign in over HTTPS and sees only this school’s identity and records.',
      verify: 'Sign out and back in, open the school dashboard and compare its identity with the deployment record. Keep credentials out of Central notes.',
      troubleshooting: 'If sign-in fails or the wrong school appears, block completion and inspect tenant resolution and session scoping. Do not reuse another school’s administrator account.'
    },
    {
      key: 'application_health', title: 'Verify shared application health', location: 'Workstation and VPS',
      explanation: 'A 200 response proves the route served HTTP; it does not by itself prove installer completion, tenant selection or school isolation.',
      commands: [command('Public site and installer GET responses', `${buildFollowingGetCheck('https://$DOMAIN/', 'Homepage GET')}\n${buildFollowingGetCheck('https://$DOMAIN/install', 'Installer GET')}`), command('Shared service status', `docker compose -p "$PROJECT" -f "$COMPOSE" ps\ndocker inspect "$SHARED_APP_CONTAINER" "$SHARED_WEB_CONTAINER" --format '{{.Name}} state={{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}not-configured{{end}}'`) ],
      expected: 'Before setup, the homepage GET may redirect to /install and finish with status 200. After setup, verify the expected school homepage. The installer GET reports its final status. Both shared services remain running and any configured health checks report healthy.',
      verify: 'Repeat browser tests after installation and administrator login. Confirm the expected school identity and that existing schools still work.',
      troubleshooting: '403: inspect hostname allowlists and auth policy. 500: inspect sanitised Laravel error logs and tenant/database selection. 502: inspect web-to-app upstream connectivity. Do not restart or recreate all school services for a single tenant issue.'
    },
    {
      key: 'logs', title: 'Review logs and record sanitised findings', location: 'VPS; inspect locally only',
      explanation: 'Review shared app and web logs around the test window. Logs can contain secrets, session identifiers or student data; never upload raw logs to Central.',
      commands: [command('Tail shared runtime logs', `docker logs --since 15m --tail 100 "$SHARED_APP_CONTAINER"\ndocker logs --since 15m --tail 100 "$SHARED_WEB_CONTAINER"`) ],
      expected: 'No unresolved startup, database, Redis, tenant-resolution, installer or gateway errors. Existing schools remain healthy.',
      verify: 'Record only sanitised error summaries, timestamps and relevant request IDs in the operator notes.',
      troubleshooting: 'If logs expose credentials or student data, stop sharing them, restrict access and follow the incident process. Use the shared release rollback procedure for a runtime regression.'
    }
  ], [appContainer, appImage, composePath, domain, gatewayContainer, runtimeId, setup, slug, webContainer, webImage]);

  const requestId = str(detail.id);
  const status = str(detail.status);
  const approved = Boolean(str(detail.approved_by_name)) && ['approved', 'failed', 'awaiting_installation', 'active', 'manual_deployment'].includes(status);
  useEffect(() => {
    const controller = new AbortController();
    api<ChecksResponse>(`/provisioning/${encodeURIComponent(requestId)}/manual-checks`, { signal: controller.signal })
      .then(result => {
        const next: Record<string, ManualCheckRecord> = {};
        for (const item of result.items) next[item.step] = item;
        setRecords(next);
        setLoadError('');
      })
      .catch(error => { if (!controller.signal.aborted) setLoadError((error as Error).message); });
    return () => controller.abort();
  }, [requestId, checksRevision]);

  const completeCount = steps.filter(step => records[step.key]?.status === 'completed').length;
  const blockedCount = steps.filter(step => records[step.key]?.status === 'blocked').length;
  const progress = steps.length ? Math.round(completeCount * 100 / steps.length) : 0;
  const allComplete = Boolean(domain) && completeCount === steps.length && blockedCount === 0;

  async function saveCheck(step: string, checkStatus: CheckStatus, notes: string) {
    const saved = await patch(`/provisioning/${encodeURIComponent(requestId)}/manual-checks/${encodeURIComponent(step)}`, { status: checkStatus, notes });
    setRecords(current => ({ ...current, [step]: { ...(current[step] || { step, reason: '' }), ...saved } as ManualCheckRecord }));
    onChecksChanged();
  }

  async function completeDeployment() {
    setBusy(true);
    setMessage('');
    try {
      await post(`/provisioning/${encodeURIComponent(requestId)}/manual-complete`, { url_check_passed: true });
      onComplete();
    } catch (error) {
      setMessage((error as Error).message);
    } finally {
      setBusy(false);
    }
  }

  function downloadRunbook() {
    const content = steps.map((step, index) => {
      const record = records[step.key];
      return `Step ${index + 1}: ${step.title}\nStatus: ${record?.status || (step.key === 'tenant_mapping' || step.key === 'isolation' ? 'blocked' : 'pending')}\nVerified by: ${record?.verified_by || '—'}\nVerified at: ${record?.verified_at || '—'}\nOperator notes: ${record?.notes || '—'}\nRun on: ${step.location}\n${step.explanation}\nExpected: ${step.expected}\nVerify: ${step.verify}\nTroubleshooting: ${step.troubleshooting}\n${step.commands.map(item => `${item.label}\n${item.text}`).join('\n')}\n`;
    }).join('\n');
    const upgrade = `Shared runtime upgrade command (approved release only):\n${buildRuntimeUpgradeCommand(runtimeId, composePath)}\n`;
    const recovery = recoveryGuidance.map(item => `${item.title}: ${item.text}`).join('\n');
    const blob = new Blob([`EduCraft360 manual deployment runbook\n${schoolName} · ${slug} · ${domain}\nShared runtime: ${runtimeId}\n\n${content}\n${upgrade}\nRecovery:\n${recovery}`], { type: 'text/plain;charset=utf-8' });
    const link = document.createElement('a');
    link.href = URL.createObjectURL(blob);
    link.download = `${slug}-manual-deployment.txt`;
    link.click();
    URL.revokeObjectURL(link.href);
  }

  if (!['pending_approval', 'approved', 'failed', 'awaiting_installation', 'active', 'manual_deployment'].includes(status)) return null;

  return <section className={styles.panel}>
    <div className="bar"><div><h2>Manual deployment runbook</h2><p>Shared application runtime · database per school</p></div><div className="toolbar"><button type="button" className="btn secondary" onClick={() => window.print()}>Print runbook</button><button type="button" className="btn secondary" onClick={downloadRunbook}>Download runbook</button></div></div>
    <p>Onboarding a school uses the existing shared Laravel/web/Nginx runtime. It does not redeploy or recreate that runtime. Runtime upgrades have a separate procedure below and affect every school using it.</p>
    {!domain && <p className="error" role="alert">The saved domain “{rawDomain || 'empty'}” is not a plain hostname. Correct the deployment record before copying commands or marking deployment complete.</p>}
    <div role="note" style={{ border: '1px solid #c28b12', background: '#fff8e6', borderRadius: 8, padding: 14, margin: '16px 0' }}><strong>Multi-school isolation gate</strong><p style={{ marginBottom: 0 }}>The current Central repository does not contain the Laravel tenant resolver. New schools remain blocked until documented evidence proves domain-to-tenant mapping and cross-school isolation for database, storage, cache, Redis, queues and AI credentials. Do not use production student data for isolation tests.</p></div>
    {loadError && <p className="error" role="alert">Checklist could not load: {loadError}</p>}
    <p>Start with Step 1 to set the generated values in one VPS shell session. The image references come from this deployment record; confirm their version and commit against its approved release manifest.</p>
    <div style={{ margin: '18px 0' }}><div className="bar"><strong>Checklist progress</strong><span>{completeCount} of {steps.length} verified ({progress}%) · {blockedCount} blocked</span></div><div role="progressbar" aria-valuenow={progress} aria-valuemin={0} aria-valuemax={100} style={{ height: 10, borderRadius: 8, background: '#e5eaf0', overflow: 'hidden' }}><div style={{ width: `${progress}%`, height: '100%', background: blockedCount ? '#c28b12' : '#16794b' }} /></div></div>
    {!approved && status !== 'manual_deployment' && <p className="error">Approval is required before checklist steps can be marked complete. Use the existing approval control above.</p>}
    <div>{steps.map((step, index) => <ManualRunbookStep key={step.key} number={index + 1} step={step} record={records[step.key] || { step: step.key, status: step.key === 'tenant_mapping' || step.key === 'isolation' ? 'blocked' : 'pending', notes: '', reason: step.key === 'tenant_mapping' || step.key === 'isolation' ? 'No school-specific evidence has been recorded in Central. Keep blocked until documented shared-runtime verification passes.' : '', verified_by: '', verified_at: null }} editable={canManage && approved} evidenceRequired={['tenant_mapping', 'database', 'storage', 'redis_queue', 'ai_credentials', 'isolation'].includes(step.key)} onSave={(nextStatus, notes) => saveCheck(step.key, nextStatus, notes)} />)}</div>
    <section style={{ borderTop: '1px solid #e5eaf0', marginTop: 20, paddingTop: 16 }}>
      <h3>Final verification</h3>
      <p>Required: DNS, HTTP/TLS, shared runtime health, tenant mapping, separate database, storage, Redis/queue scope, AI credentials, installer, administrator login and sanitized logs.</p>
      <div className="toolbar" aria-label="Final verification status">{steps.map(step => <span key={step.key}><strong>{step.title}:</strong> <span className={`badge ${records[step.key]?.status || (step.key === 'tenant_mapping' || step.key === 'isolation' ? 'blocked' : 'pending')}`}>{(records[step.key]?.status || (step.key === 'tenant_mapping' || step.key === 'isolation' ? 'blocked' : 'pending')).replaceAll('_', ' ')}</span></span>)}</div>
      <p><strong>Administrator confirmation:</strong> {detail.requested_by_name ? str(detail.requested_by_name) : 'Not recorded'}. <strong>Approver:</strong> {detail.approved_by_name ? str(detail.approved_by_name) : 'Not approved'}.</p>
      {message && <p className="error" role="alert">{message}</p>}
      {str(detail.status) === 'manual_deployment' && <p className="success">Manual deployment completion is recorded. Checklist changes reopen the deployment for verification.</p>}
      {canManage && approved && status !== 'manual_deployment' && <button type="button" className="btn" disabled={!allComplete || busy} onClick={() => void completeDeployment()}>{busy ? 'Recording…' : 'Mark school deployment complete'}</button>}
      {!allComplete && <p className="error">Completion is disabled until every mandatory check is completed and all blocked steps are resolved with required evidence.</p>}
    </section>
    <details style={{ marginTop: 20, borderTop: '1px solid #e5eaf0', paddingTop: 14 }}>
      <summary><strong>Separate procedure: upgrade the shared runtime</strong></summary>
      <p>This changes the Laravel/web services used by every school on runtime <code>{runtimeId}</code>. Do not use this for ordinary school onboarding. Review affected schools, verify compatibility, record current digests and prepare database and persistent-storage backups before an upgrade. A Compose file backup alone is not a database or storage backup.</p>
      <ol>
        <li>Check the approved release manifest for new app/web digest references, version, commit and compatibility notes.</li>
        <li>Review all schools using this runtime and arrange a maintenance window.</li>
        <li>Record current image references and take the established database and storage backups.</li>
        <li>Stage a reviewed Compose file with only approved image-reference changes. Do not use unrestricted string replacement against YAML.</li>
        <li>Validate the staged file, then apply it with the manual command below. This is a runtime mutation and must be approved by the responsible administrator.</li>
        <li>Verify image revisions, health, gateway, homepage, installer and representative tenant isolation checks. If any fail, restore the saved Compose file and previous image digests, recreate only app/web, and verify again.</li>
      </ol>
      <Code>{`# This is an optional, approved runtime upgrade—not a school onboarding command\n# Take database and storage backups through the existing backup procedure first\ntest ! -e "$COMPOSE.previous" && cp -a -- "$COMPOSE" "$COMPOSE.previous"\n\n# Prepare an adjacent staged Compose file with only reviewed, manifest-approved image digest changes\nread -r -p 'Path to staged Compose file in the same directory: ' NEXT_COMPOSE\ntest -f "$NEXT_COMPOSE"\ntest "$(dirname "$NEXT_COMPOSE")" = "$(dirname "$COMPOSE")"\ndocker compose -p "$PROJECT" -f "$NEXT_COMPOSE" config --quiet\n\n# After approval, atomically replace the Compose file, then validate/pull/recreate shared app and web\nmv -- "$NEXT_COMPOSE" "$COMPOSE"\n${buildRuntimeUpgradeCommand(runtimeId, composePath)}\n\ndocker exec "$GATEWAY_CONTAINER" nginx -t`}</Code>
      <p>If gateway configuration was changed as part of the approved release, reload only after its test passes with <code>docker exec "$GATEWAY_CONTAINER" nginx -s reload</code>. A Compose backup does not back up databases or persistent storage.</p>
      <h4>Rollback after a failed shared release</h4>
      <p>Use only after confirming the backup contains the previous image digests and the responsible administrator authorises rollback:</p>
      <Code>{`test -f "$COMPOSE.previous"\ncp -a -- "$COMPOSE.previous" "$COMPOSE"\ndocker compose -p "$PROJECT" -f "$COMPOSE" config --quiet\ndocker compose -p "$PROJECT" -f "$COMPOSE" up -d --no-deps --no-build --pull never --force-recreate app web\ndocker compose -p "$PROJECT" -f "$COMPOSE" ps\ndocker exec "$GATEWAY_CONTAINER" nginx -t`}</Code>
      <p>Do not run these upgrade commands while onboarding an individual school. Keep the prior image digests and Compose file available for rollback.</p>
    </details>
    <details style={{ marginTop: 16 }}><summary><strong>Recovery reference</strong></summary><ul>{recoveryGuidance.map(item => <li key={item.title}><strong>{item.title}:</strong> {item.text}</li>)}</ul></details>
  </section>;
}
