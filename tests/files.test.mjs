import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import path from 'node:path';
import { createHash, randomUUID } from 'node:crypto';
import { binary, startRuntime } from './support/runtime.mjs';
import { validateContract } from '../scripts/contract-validator.mjs';

function cli(runtime, args, schema = 'result') {
  const output = spawnSync(binary, [...args, '--json', '--non-interactive'], {
    encoding: 'utf8',
    env: { ...process.env, WARIGARI_DATA_DIR: runtime.dataDirectory }
  });
  assert.equal(output.error, undefined);
  const result = JSON.parse(output.stdout);
  assert.deepEqual(validateContract(schema, result), []);
  return { ...result, exit: output.status };
}

test('CLI and HTTP perform reviewed edits, resolve collisions, keep files, and restore quarantine', async () => {
  const runtime = await startRuntime();
  try {
    const created = cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']);
    assert.equal(created.ok, true);
    const workspaceId = created.data.receipt.workspaceId;
    const run = (args) => cli(runtime, [...args, '--workspace', workspaceId]);
    assert.equal(run(['category', 'add', '--name', 'Company', '--yes']).ok, true);
    let catalog = run(['category', 'list']);
    assert.deepEqual(validateContract('catalog-view', catalog.data), []);
    const company = catalog.data.categories.find((item) => item.name === 'Company').id;
    assert.equal(
      run(['category', 'add', '--name', 'Personal', '--parent', company, '--yes']).ok,
      true
    );
    catalog = run(['category', 'list']);
    const personal = catalog.data.categories.find((item) => item.name === 'Personal').id;
    const repo = path.join(runtime.workspaceRoot, 'Company', 'Personal', 'project');
    mkdirSync(repo);
    const gitEnv = Object.fromEntries(
      Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('GIT_'))
    );
    assert.equal(
      spawnSync('git', ['init', '--template=', '--initial-branch=main', repo], { env: gitEnv })
        .status,
      0
    );
    writeFileSync(path.join(repo, 'local-work.txt'), 'uncommitted work');
    const added = run([
      'repo',
      'add',
      '--path',
      'Company/Personal/project',
      '--category',
      personal,
      '--yes'
    ]);
    assert.equal(added.ok, true, JSON.stringify(added));
    const repository = run(['repo', 'list']).data.repositories[0].id;
    const details = run([
      'repo', 'edit', repository, '--tag', 'oss', '--tag', 'cli',
      '--description', 'Developer workspace tool', '--plan'
    ]);
    assert.equal(details.ok, true, JSON.stringify(details));
    assert.equal(details.data.willChangeProjectFiles, false);
    const detailsApplied = run(['plan', 'apply', details.data.plan.id]);
    assert.equal(detailsApplied.ok, true, JSON.stringify(detailsApplied));
    assert.equal(detailsApplied.data.projectFilesChanged, false);
    const annotated = run(['repo', 'list']).data;
    assert.deepEqual(validateContract('catalog-view', annotated), []);
    assert.deepEqual(annotated.repositories[0].tags, ['cli', 'oss']);
    assert.equal(annotated.repositories[0].description, 'Developer workspace tool');
    assert.equal(run(['repo', 'edit', repository, '--description', 'line one\nline two', '--plan']).ok, false);
    const snapshot = readFileSync(path.join(runtime.dataDirectory, 'state.json'));
    const backup = 'snapshot-' + createHash('sha256').update(snapshot).digest('hex') + '.json';
    const cleared = run(['repo', 'edit', repository, '--clear-tags', '--description', '', '--yes']);
    assert.equal(cleared.ok, true, JSON.stringify(cleared));
    const unannotated = run(['repo', 'list']).data.repositories[0];
    assert.equal(Object.hasOwn(unannotated, 'tags'), false);
    assert.equal(Object.hasOwn(unannotated, 'description'), false);
    const recover = ['repo', 'edit', repository, '--metadata-backup', backup];
    assert.equal(run([...recover, '--yes']).ok, false);
    const preview = run([...recover, '--plan']);
    assert.equal(preview.ok, true, JSON.stringify(preview));
    assert.equal(preview.data.willChangeProjectFiles, false);
    assert.equal(run(['plan', 'apply', preview.data.plan.id]).ok, true);
    const restoredMetadata = run(['repo', 'list']).data.repositories[0];
    assert.deepEqual(restoredMetadata.tags, ['cli', 'oss']);
    assert.equal(restoredMetadata.description, 'Developer workspace tool');
    assert.equal(restoredMetadata.directoryName, unannotated.directoryName);
    const planned = run(['repo', 'rename', repository, '--name', 'renamed', '--plan']);
    assert.equal(planned.data.willChangeProjectFiles, true);
    assert.equal(existsSync(repo), true);
    const url = runtime.result.data.url;
    const token = new URLSearchParams(new URL(runtime.launchURL).hash.slice(1)).get('bootstrap');
    const session = await fetch(`${url}/api/v1/session/bootstrap`, {
      method: 'POST',
      headers: { Origin: url, 'Content-Type': 'application/json' },
      body: JSON.stringify({ token })
    });
    const csrf = (await session.json()).data.csrfToken;
    const applied = await (
      await fetch(`${url}/api/v1/commands`, {
        method: 'POST',
        headers: {
          Origin: url,
          'Content-Type': 'application/json',
          Cookie: session.headers.get('set-cookie').split(';')[0],
          'X-Warigari-CSRF': csrf
        },
        body: JSON.stringify({
          apiVersion: 1,
          requestId: `req_${randomUUID()}`,
          command: 'plan.apply',
          workspaceId,
          mode: 'execute',
          arguments: { planId: planned.data.plan.id }
        })
      })
    ).json();
    assert.equal(applied.ok, true, JSON.stringify(applied));
    assert.equal(applied.data.projectFilesChanged, true);
    const operationId = applied.data.receipt.operationId;
    const operationPage = cli(runtime, ['operation', 'history', '--operation', operationId]);
    assert.deepEqual(validateContract('operation-history', operationPage.data), []);
    assert.deepEqual(operationPage.data.entries.map(({ id, kind, state, actions }) => ({ id, kind, state, actions })), [
      { id: operationId, kind: 'file', state: 'succeeded', actions: [] }
    ]);
    const sharedHistory = await (await fetch(`${url}/api/v1/commands`, {
      method: 'POST',
      headers: {
        Origin: url,
        'Content-Type': 'application/json',
        Cookie: session.headers.get('set-cookie').split(';')[0],
        'X-Warigari-CSRF': csrf
      },
      body: JSON.stringify({
        apiVersion: 1, requestId: `req_${randomUUID()}`, command: 'operation.history',
        mode: 'execute', arguments: { operationId }
      })
    })).json();
    assert.equal(sharedHistory.ok, true, JSON.stringify(sharedHistory));
    assert.deepEqual(sharedHistory.data, operationPage.data);
    assert.equal(
      readFileSync(
        path.join(runtime.workspaceRoot, 'Company/Personal/renamed/local-work.txt'),
        'utf8'
      ),
      'uncommitted work'
    );
    mkdirSync(path.join(runtime.workspaceRoot, 'Company/Occupied'));
    writeFileSync(path.join(runtime.workspaceRoot, 'Company/Occupied/preserve.txt'), 'occupied');
    const blocked = run(['category', 'rename', personal, '--name', 'Occupied', '--plan']);
    assert.equal(blocked.data.plan.state, 'blocked');
    const refused = run(['plan', 'apply', blocked.data.plan.id]);
    assert.equal(refused.exit, 3);
    assert.equal(refused.errors[0].code, 'PLAN_BLOCKED');
    const resolved = run([
      'plan',
      'resolve',
      blocked.data.plan.id,
      '--conflict',
      blocked.data.plan.conflicts[0].id,
      '--choice',
      'choose-placement',
      '--name',
      'Portfolio'
    ]);
    assert.equal(resolved.ok, true, JSON.stringify(resolved));
    const resolutionApplied = run(['plan', 'apply', resolved.data.plan.id]);
    assert.equal(resolutionApplied.ok, true, JSON.stringify({ resolved, resolutionApplied }));
    assert.equal(
      readFileSync(
        path.join(runtime.workspaceRoot, 'Company/Portfolio/renamed/local-work.txt'),
        'utf8'
      ),
      'uncommitted work'
    );
    assert.equal(
      readFileSync(path.join(runtime.workspaceRoot, 'Company/Occupied/preserve.txt'), 'utf8'),
      'occupied'
    );
    const missingPolicy = run(['repo', 'remove', repository, '--yes']);
    assert.equal(missingPolicy.exit, 3);
    const kept = run(['repo', 'remove', repository, '--keep-files', '--yes']);
    assert.equal(kept.ok, true);
    assert.equal(kept.data.projectFilesChanged, false);
    assert.equal(
      existsSync(path.join(runtime.workspaceRoot, 'Company/Portfolio/renamed/local-work.txt')),
      true
    );
    const quarantined = run([
      'category',
      'remove',
      personal,
      '--quarantine',
      '--acknowledge-risk',
      '--yes'
    ]);
    assert.equal(quarantined.ok, true, JSON.stringify(quarantined));
    const trash = run(['trash', 'list']);
    assert.deepEqual(validateContract('trash-list', trash.data), []);
    assert.equal(trash.data.receipts.length, 1);
    const receipt = trash.data.receipts[0];
    assert.equal(receipt.state, 'quarantined');
    const restored = run([
      'trash',
      'restore',
      receipt.operationId,
      receipt.entityId,
      '--destination',
      'Company/Recovered',
      '--yes'
    ]);
    assert.equal(restored.ok, true, JSON.stringify(restored));
    assert.equal(
      readFileSync(
        path.join(runtime.workspaceRoot, 'Company/Recovered/renamed/local-work.txt'),
        'utf8'
      ),
      'uncommitted work'
    );
    const history = cli(runtime, ['operation', 'list']);
    assert.deepEqual(validateContract('operation-list', history.data), []);
    for (const row of history.data.operations) {
      assert.equal(row.operation.state, 'succeeded');
      assert.deepEqual(validateContract('operation-view', row), []);
    }
    assert.equal(run(['trash', 'list']).data.receipts[0].state, 'restored');
  } finally {
    await runtime.stop();
  }
});

test('quarantine purge requires review and explicit job approval on migrated catalogs', async () => {
  const runtime = await startRuntime();
  try {
    const workspace = cli(runtime, ['workspace', 'create', '--root', runtime.workspaceRoot, '--yes']).data.receipt.workspaceId;
    const run = (...args) => cli(runtime, [...args, '--workspace', workspace]);
    run('category', 'add', '--name', 'Saved', '--yes');
    const entity = run('category', 'list').data.categories[0].id;
    const source = run('category', 'remove', entity, '--quarantine', '--yes').data.receipt.operationId;
    const review = cli(runtime, ['catalog', 'migrate']).data.review;
    assert.equal(cli(runtime, ['catalog', 'migrate', '--expect-review', review, '--yes']).ok, true);
    const purge = ['trash', 'purge', source, entity];
    assert.equal(run(...purge, '--plan').ok, false);
    assert.equal(run(...purge, '--acknowledge-risk', '--yes').ok, false);
    const plan = run(...purge, '--acknowledge-risk', '--plan').data.plan;
    assert.equal(plan.actions.find(action => action.kind === 'purge').path, 'Saved');
    assert.equal(run('job', 'submit', plan.id, '--wait').ok, false);
    assert.equal(run('trash', 'inspect').data.receipts[0].status, 'recoverable');
    const job = cli(runtime, ['job', 'submit', plan.id, '--workspace', workspace, '--yes', '--wait'], 'job-result');
    assert.equal(job.data.result.ok, true);
    assert.equal(run('trash', 'inspect').data.receipts[0].status, 'purged');
    assert.deepEqual(run('trash', 'list').data.receipts, []);
  } finally {
    await runtime.stop();
  }
});
