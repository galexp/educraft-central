export function shellQuote(value) {
  return `'${String(value).replaceAll("'", "'\\''")}'`;
}

export function deploymentHostname(value) {
  try {
    const input = String(value).trim();
    const parsed = new URL(input.includes('://') ? input : `https://${input}`);
    const hostname = parsed.hostname.replace(/\.$/, '').toLowerCase();
    const labels = hostname.split('.');
    if (!['http:', 'https:'].includes(parsed.protocol) || parsed.username || parsed.password || parsed.port || parsed.search || parsed.hash || (parsed.pathname !== '/' && parsed.pathname !== '') || hostname.length > 253 || labels.length < 2) return '';
    if (!labels.every(label => label.length <= 63 && /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/i.test(label)) || !/[a-z]/i.test(labels.at(-1)) || /^\d+(?:\.\d+){3}$/.test(hostname)) return '';
    return hostname;
  } catch {
    return '';
  }
}

export function deploymentVariables(values) {
  const names = [
    'SCHOOL_SLUG', 'DOMAIN', 'PROJECT', 'COMPOSE', 'SHARED_APP_CONTAINER',
    'SHARED_WEB_CONTAINER', 'GATEWAY_CONTAINER', 'APP_IMAGE', 'WEB_IMAGE',
  ];
  return `${names.map((name) => `${name}=${shellQuote(values[name] ?? '')}`).join('\n')}\nexport ${names.join(' ')}`;
}

export function buildRuntimeUpgradeCommand(project, compose) {
  return [
    `PROJECT=${shellQuote(project)}`,
    `COMPOSE=${shellQuote(compose)}`,
    'docker compose -p "$PROJECT" -f "$COMPOSE" config --quiet',
    'docker compose -p "$PROJECT" -f "$COMPOSE" pull app web',
    'docker compose -p "$PROJECT" -f "$COMPOSE" up -d --no-deps --no-build --pull never --force-recreate app web',
    'docker compose -p "$PROJECT" -f "$COMPOSE" ps',
  ].join('\n');
}

export function buildHttpStatusCheck(url, label, timeoutSeconds = 15) {
  return `curl -sS --max-time ${timeoutSeconds} -o /dev/null -w '${label} status=%{http_code}\\nRedirect to: %{redirect_url}\\n' "${url}"`;
}

export function buildFollowingGetCheck(url, label, timeoutSeconds = 20) {
  return `curl -sSL --max-time ${timeoutSeconds} -o /dev/null -w '${label} final URL: %{url_effective}\\n${label} final status: %{http_code}\\nRedirects: %{num_redirects}\\n' "${url}"`;
}

export const recoveryGuidance = [
  { title: 'DNS failure', text: 'Rerun A and AAAA lookups from outside the VPS. Correct DNS and wait for propagation before changing the gateway.' },
  { title: 'Gateway configuration failure', text: 'Run nginx -t in the verified Docker gateway. Restore the last known-good host config and do not reload if validation fails.' },
  { title: 'HTTP 403', text: 'Check the domain allowlist, tenant mapping and policy logs; do not disable authentication to make the page respond.' },
  { title: 'HTTP 500', text: 'Inspect sanitised Laravel logs and the tenant/database diagnostic. Preserve other schools’ data.' },
  { title: 'HTTP 502', text: 'Check shared web-to-app upstream connectivity and shared runtime health. Do not create another school runtime.' },
  { title: 'TLS failure', text: 'Verify hostname, DNS, challenge routing and certificate paths. Never use curl -k.' },
  { title: 'Installer failure', text: 'Preserve sanitised errors. Do not run migrate:fresh, db:wipe or generic migrations.' },
  { title: 'Wrong tenant or isolation failure', text: 'Block the tenant and stop onboarding immediately. Disable its domain mapping through the documented Laravel procedure and prevent further live traffic.' },
  { title: 'Database failure', text: 'Verify only this school’s restricted account and secret delivery. Never modify another school’s grants or database.' },
  { title: 'Failed shared runtime release', text: 'Restore the saved Compose file and previous image digests, recreate only the shared app/web services, then verify. Do not roll back databases without a separate reviewed recovery plan.' },
];
