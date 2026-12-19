import { test, describe } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { runCheck } from './check.mjs';

const contractId = 'CAVRQGH5C3VRQGH5C3VRQGH5C3VRQGH5C3VRQGH5C3VRQGH5C3VRQGH5';

function makeHealthyKeys(count, ttl = 5000) {
  return Array.from({ length: count }, (_, i) => ({
    key_xdr: `HEALTHY_${String(i).padStart(4, '0')}`,
    durability: 'persistent',
    ledgers_until_expiry: ttl + i,
  }));
}

function makePaginatedFetch(pagesByCursor) {
  const storageRequests = [];
  const fetchImpl = async (url) => {
    const parsed = new URL(url);
    if (parsed.pathname.endsWith('/stats')) {
      return { ok: true, status: 200, statusText: 'OK', json: async () => ({ last_synced_ledger: 1000 }) };
    }
    if (parsed.pathname.endsWith('/health-score')) {
      return { ok: true, status: 200, statusText: 'OK', json: async () => ({ score: 95 }) };
    }
    if (parsed.pathname.endsWith('/storage')) {
      const cursor = parsed.searchParams.get('cursor') ?? '';
      storageRequests.push({ url, cursor, limit: parsed.searchParams.get('limit') });
      const page = pagesByCursor[cursor];
      if (!page) {
        return { ok: false, status: 500, statusText: 'Unexpected Cursor', json: async () => ({}) };
      }
      return {
        ok: page.status ? page.status >= 200 && page.status < 300 : true,
        status: page.status ?? 200,
        statusText: page.statusText ?? 'OK',
        json: async () => page.body,
      };
    }
    return { ok: false, status: 404, statusText: 'Not Found', json: async () => ({}) };
  };
  return { fetchImpl, storageRequests };
}

describe('sorolens-check storage pagination', () => {
  test('fails TTL threshold when 200 healthy keys are on page 1 and 1 short-lived key is on page 2, counting all 201 keys', async () => {
    const { fetchImpl, storageRequests } = makePaginatedFetch({
      '': {
        body: {
          storage: makeHealthyKeys(200, 5000),
          next_cursor: 'page-2-cursor',
        },
      },
      'page-2-cursor': {
        body: {
          storage: [
            { key_xdr: 'URGENT_KEY_0201', durability: 'persistent', ledgers_until_expiry: 42 },
          ],
          next_cursor: '',
        },
      },
    });

    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'sorolens-check-'));
    const outputFile = path.join(tmpDir, 'github-output.txt');
    const summaryFile = path.join(tmpDir, 'github-summary.md');
    const prevOutput = process.env.GITHUB_OUTPUT;
    const prevSummary = process.env.GITHUB_STEP_SUMMARY;
    process.env.GITHUB_OUTPUT = outputFile;
    process.env.GITHUB_STEP_SUMMARY = summaryFile;

    const errors = [];
    let caught = null;
    try {
      await runCheck({
        contractId,
        minTtlLedgers: 500,
        fetchImpl,
        log: () => {},
        errorLog: (msg) => errors.push(msg),
      });
    } catch (err) {
      caught = err;
    } finally {
      if (prevOutput === undefined) delete process.env.GITHUB_OUTPUT;
      else process.env.GITHUB_OUTPUT = prevOutput;
      if (prevSummary === undefined) delete process.env.GITHUB_STEP_SUMMARY;
      else process.env.GITHUB_STEP_SUMMARY = prevSummary;
    }

    assert.ok(caught, 'expected runCheck to reject when page 2 key violates minTtlLedgers');
    assert.equal(storageRequests.length, 2);
    assert.equal(storageRequests[0].cursor, '');
    assert.equal(storageRequests[1].cursor, 'page-2-cursor');
    assert.equal(caught.outputs.status, 'failed');
    assert.equal(caught.outputs['storage-count'], '201');
    assert.equal(caught.outputs['min-ttl'], '42');
    assert.equal(errors.some((e) => e.includes('URGENT_KEY_0201') && e.includes('42 ledgers remaining')), true);

    const outputText = fs.readFileSync(outputFile, 'utf8');
    assert.match(outputText, /storage-count=201/);
    assert.match(outputText, /min-ttl=42/);

    const summaryText = fs.readFileSync(summaryFile, 'utf8');
    assert.match(summaryText, /\| Storage Entries \| 201 \|/);
    assert.match(summaryText, /42 ledgers/);

    fs.rmSync(tmpDir, { recursive: true, force: true });
  });

  test('aggregates count and minimum TTL across multiple healthy pages', async () => {
    const { fetchImpl, storageRequests } = makePaginatedFetch({
      '': {
        body: {
          storage: makeHealthyKeys(200, 1000),
          next_cursor: 'cursor+with/special=chars',
        },
      },
      'cursor+with/special=chars': {
        body: {
          storage: [
            { key_xdr: 'LATER_PAGE_MIN', durability: 'instance', ledgers_until_expiry: 600 },
          ],
          next_cursor: null,
        },
      },
    });

    const outputs = await runCheck({
      contractId,
      minTtlLedgers: 500,
      minHealthScore: 80,
      fetchImpl,
      log: () => {},
    });

    assert.equal(storageRequests.length, 2);
    assert.equal(outputs.status, 'passed');
    assert.equal(outputs['storage-count'], '201');
    assert.equal(outputs['min-ttl'], '600');
  });

  test('stops with a diagnostic when next_cursor repeats', async () => {
    const { fetchImpl, storageRequests } = makePaginatedFetch({
      '': {
        body: {
          storage: makeHealthyKeys(2, 5000),
          next_cursor: 'loop-cursor',
        },
      },
      'loop-cursor': {
        body: {
          storage: makeHealthyKeys(2, 5000),
          next_cursor: 'loop-cursor',
        },
      },
    });

    const errors = [];
    let caught = null;
    try {
      await runCheck({
        contractId,
        minTtlLedgers: 500,
        fetchImpl,
        log: () => {},
        errorLog: (msg) => errors.push(msg),
      });
    } catch (err) {
      caught = err;
    }

    assert.ok(caught, 'expected runCheck to fail on repeated cursor');
    assert.equal(storageRequests.length, 2);
    assert.equal(caught.outputs['storage-count'], '4');
    assert.equal(errors.some((e) => e.includes('repeated next_cursor') && e.includes('loop-cursor')), true);
  });

  test('stops with a diagnostic on a multi-page cursor cycle', async () => {
    const { fetchImpl, storageRequests } = makePaginatedFetch({
      '': {
        body: {
          storage: makeHealthyKeys(1, 5000),
          next_cursor: 'cursor-a',
        },
      },
      'cursor-a': {
        body: {
          storage: makeHealthyKeys(1, 5000),
          next_cursor: 'cursor-b',
        },
      },
      'cursor-b': {
        body: {
          storage: makeHealthyKeys(1, 5000),
          next_cursor: 'cursor-a',
        },
      },
    });

    await assert.rejects(
      async () => runCheck({ contractId, minTtlLedgers: 500, fetchImpl, log: () => {}, errorLog: () => {} }),
      /repeated next_cursor "cursor-a"/
    );
    assert.equal(storageRequests.length, 3);
  });
});
