import { test, expect } from '@playwright/test';
import { startRuntime } from '../support/runtime.mjs';

const jobs = [
  { id: 'req_11111111-1111-4111-8111-111111111111', command: 'plan.apply' },
  { id: 'req_22222222-2222-4222-8222-222222222222', command: 'profile.apply' }
];

test('a second reload keeps jobs still awaiting their first status response', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    await page.goto(runtime.launchURL);
    await page.waitForSelector('main.workbench-content');
    await page.evaluate(rows => sessionStorage.setItem('warigari.jobs', JSON.stringify(rows)), jobs);
    const reads: string[] = [];
    await page.route('**/api/v2/jobs', async route => {
      const { action, jobId } = route.request().postDataJSON();
      expect(action).toBe('show');
      reads.push(jobId);
      if (reads.length === 2) return;
      await route.fulfill({ json: { apiVersion: 2, ok: true, data: { id: jobId, state: 'completed', result: { ok: true } } } });
    });
    await page.reload();
    await expect.poll(() => reads.slice()).toEqual(jobs.map(row => row.id));
    expect(await page.evaluate(() => sessionStorage.getItem('warigari.jobs'))).toBe(JSON.stringify([jobs[1]]));
    await page.reload();
    await expect.poll(() => reads.slice()).toEqual([jobs[0].id, jobs[1].id, jobs[1].id]);
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('warigari.jobs'))).toBe('[]');
  } finally {
    await runtime.stop();
  }
});

test('a failed status request does not stop recovery of other running jobs', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    await page.goto(runtime.launchURL);
    await page.waitForSelector('main.workbench-content');
    await page.evaluate(rows => sessionStorage.setItem('warigari.jobs', JSON.stringify(rows)), jobs);
    const reads: string[] = [];
    await page.route('**/api/v2/jobs', async route => {
      const { action, jobId } = route.request().postDataJSON();
      expect(action).toBe('show');
      reads.push(jobId);
      if (jobId === jobs[0].id) return route.abort('connectionreset');
      const data = reads.length === 2
        ? { id: jobId, state: 'running' }
        : { id: jobId, state: 'completed', result: { ok: true } };
      await route.fulfill({ json: { apiVersion: 2, ok: true, data } });
    });
    await page.reload();
    await expect.poll(() => reads.slice()).toEqual([jobs[0].id, jobs[1].id, jobs[1].id]);
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('warigari.jobs'))).toBe(JSON.stringify([jobs[0]]));
  } finally {
    await runtime.stop();
  }
});

test('a job queued during reload is observed to completion without restarting it', async ({ page }) => {
  const runtime = await startRuntime({ uiArgs: ['--no-auto-sync'] });
  try {
    await page.goto(runtime.launchURL);
    await page.waitForSelector('main.workbench-content');
    await page.evaluate(job => sessionStorage.setItem('warigari.jobs', JSON.stringify([job])), jobs[0]);
    const actions: string[] = [];
    await page.route('**/api/v2/jobs', async route => {
      const { action, jobId } = route.request().postDataJSON();
      actions.push(action);
      expect(jobId).toBe(jobs[0].id);
      const state = actions.length === 1 ? 'queued' : actions.length === 2 ? 'running' : 'completed';
      const data = { id: jobId, state, ...(state === 'completed' ? { result: { ok: true } } : {}) };
      await route.fulfill({ json: { apiVersion: 2, ok: true, data } });
    });
    await page.reload();
    await expect(page.locator('.job-monitor summary')).toContainText('(1)');
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('warigari.jobs'))).toBe('[]');
    expect(actions).toEqual(['show', 'show', 'show']);
    await expect(page.locator('.job-monitor summary')).toContainText('(0)');
  } finally {
    await runtime.stop();
  }
});
