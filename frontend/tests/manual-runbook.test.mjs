import test from 'node:test';
import assert from 'node:assert/strict';
import { buildFollowingGetCheck, buildHttpStatusCheck, buildRuntimeUpgradeCommand, deploymentHostname, deploymentVariables, recoveryGuidance, shellQuote } from '../lib/manual-runbook.mjs';

test('shell quoting safely escapes a single quote', () => {
  assert.equal(shellQuote("academy's-domain"), "'academy'\\''s-domain'");
});

test('school domain generation accepts only a plain DNS hostname', () => {
  assert.equal(deploymentHostname('https://Demo.EduCraft360.com/'), 'demo.educraft360.com');
  assert.equal(deploymentHostname('demo.educraft360.com'), 'demo.educraft360.com');
  for (const value of ['https://demo.educraft360.com/path', 'https://user:pass@demo.educraft360.com', 'https://demo.educraft360.com:8443', 'demo.educraft360.com?target=other', 'https://127.0.0.1/']) {
    assert.equal(deploymentHostname(value), '', `unsafe domain accepted: ${value}`);
  }
});

test('school variables are generated from the deployment record, including approved digests', () => {
  const values = {
    SCHOOL_SLUG: 'new-school-19ab42',
    DOMAIN: 'new-school.educraft360.com',
    PROJECT: 'educraft360-shared',
    COMPOSE: '/home/galexp/shared/compose.yml',
    SHARED_APP_CONTAINER: 'shared-app-1',
    SHARED_WEB_CONTAINER: 'shared-web-1',
    GATEWAY_CONTAINER: 'shared-nginx',
    APP_IMAGE: 'registry/app@sha256:' + 'a'.repeat(64),
    WEB_IMAGE: 'registry/web@sha256:' + 'b'.repeat(64),
  };
  const generated = deploymentVariables(values);
  for (const [name, value] of Object.entries(values)) assert.ok(generated.includes(`${name}=${shellQuote(value)}`));
  assert.ok(generated.includes('export SCHOOL_SLUG DOMAIN PROJECT COMPOSE'));
  assert.ok(!generated.includes('precious-academy'));
  const withUntrustedSecretField = deploymentVariables({ ...values, DATABASE_PASSWORD: 'must-not-appear' });
  assert.ok(!withUntrustedSecretField.includes('must-not-appear'));
});

test('runtime upgrade command quotes the configured shared runtime values', () => {
  const command = buildRuntimeUpgradeCommand('shared runtime', '/opt/school files/compose.yml');
  assert.ok(command.includes(`PROJECT=${shellQuote('shared runtime')}`));
  assert.ok(command.includes(`COMPOSE=${shellQuote('/opt/school files/compose.yml')}`));
  assert.ok(command.includes('-p "$PROJECT" -f "$COMPOSE"'));
  assert.ok(command.includes('--no-deps --no-build --pull never --force-recreate app web'));
  assert.ok(!command.includes('educraft-school-'));
});

test('public runbook checks use GET and report the final URL and status', () => {
  const redirect = buildHttpStatusCheck('http://$DOMAIN/', 'HTTP redirect');
  const homepage = buildFollowingGetCheck('https://$DOMAIN/', 'Homepage GET');
  const installer = buildFollowingGetCheck('https://$DOMAIN/install', 'Installer GET');
  assert.ok(redirect.startsWith('curl -sS '));
  for (const command of [homepage, installer]) {
    assert.ok(command.startsWith('curl -sSL '));
    assert.ok(command.includes('%{url_effective}'));
    assert.ok(command.includes('%{http_code}'));
    assert.ok(!command.includes(' -I'));
    assert.ok(!command.includes(' -f'));
  }
});

test('recovery guidance covers common failures and prohibits destructive database actions', () => {
  const guidance = recoveryGuidance.map(item => `${item.title}: ${item.text}`).join('\n');
  for (const expected of ['DNS failure', 'Gateway configuration failure', 'HTTP 403', 'HTTP 500', 'HTTP 502', 'TLS failure', 'Installer failure', 'Wrong tenant', 'Database failure', 'Failed shared runtime release']) {
    assert.ok(guidance.includes(expected), `recovery guidance missing ${expected}`);
  }
  assert.ok(guidance.includes('Do not run migrate:fresh'));
  assert.ok(guidance.includes('Do not create another school runtime'));
});
