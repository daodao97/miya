#!/usr/bin/env node
import { randomUUID } from 'node:crypto';
import { constants } from 'node:fs';
import { access, readFile, realpath } from 'node:fs/promises';
import { delimiter, dirname, join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { setTimeout as sleep } from 'node:timers/promises';
import { parseArgs } from 'node:util';

const usage = `Usage:
  gemini-web tabs [--profile ID]
  gemini-web status --url URL [--profile ID]
  gemini-web read --url URL [--profile ID]
  gemini-web ask [--url URL] [--profile ID] [--timeout SECONDS] [PROMPT]

OpenCLI opens the conversation in a background browser session.
Pass a root Gemini URL (such as https://gemini.google.com/app or /devmode), or
omit --url for ask, to start a new conversation and return its generated URL.
You can also pass --tab ID to use the URL of an existing Gemini tab.
An ask without PROMPT reads stdin. Successful output is JSON.
Requires @jackwener/opencli 2.0.3 and its connected Chrome extension.
Set OPENCLI_BIN if opencli is outside PATH.`;

async function loadOpenCLI() {
  const candidates = process.env.OPENCLI_BIN
    ? [resolve(process.env.OPENCLI_BIN)]
    : (process.env.PATH ?? '').split(delimiter).filter(Boolean).map(dir => join(dir, 'opencli'));
  for (const candidate of candidates) {
    if (!await access(candidate, constants.X_OK).then(() => true, () => false)) continue;
    const root = resolve(dirname(await realpath(candidate)), '../..');
    const manifest = await readFile(join(root, 'package.json'), 'utf8').catch(() => '');
    if (!manifest) continue;
    const pkg = JSON.parse(manifest);
    if (pkg.name !== '@jackwener/opencli') continue;
    if (pkg.version !== '2.0.3') throw new Error(`Expected OpenCLI 2.0.3, found ${pkg.version}.`);
    const load = path => import(pathToFileURL(join(root, path)).href);
    const [bridge, browser, gemini] = await Promise.all([
      load('dist/src/browser/daemon-client.js'),
      load('dist/src/browser/utils.js'),
      load('clis/gemini/utils.js'),
    ]);
    return { bridge, browser, gemini };
  }
  throw new Error('OpenCLI 2.0.3 was not found. Set OPENCLI_BIN to its executable.');
}

function geminiURL(raw) {
  if (typeof raw !== 'string') return '';
  try {
    const url = new URL(raw);
    return url.origin === 'https://gemini.google.com' ? url.origin + url.pathname.replace(/\/$/, '') : '';
  } catch {
    return '';
  }
}

function isConversationURL(raw) {
  const canonical = geminiURL(raw);
  return Boolean(canonical && /^(?:\/u\/\d+)?\/(?:app|devmode)\/[a-zA-Z0-9_-]+$/.test(new URL(canonical).pathname));
}

function isRootURL(raw) {
  const canonical = geminiURL(raw);
  return Boolean(canonical && /^(?:\/u\/\d+)?\/(?:app|devmode)$/.test(new URL(canonical).pathname));
}

async function main() {
  const { values, positionals: [command, ...input] } = parseArgs({
    allowPositionals: true,
    options: {
      help: { type: 'boolean', short: 'h' },
      version: { type: 'boolean', short: 'V' },
      tab: { type: 'string' },
      url: { type: 'string' },
      profile: { type: 'string' },
      timeout: { type: 'string', default: '120' },
    },
  });
  if (values.version) {
    console.log('gemini-web 0.2.0');
    return;
  }
  if (values.help || !command) {
    console.log(usage);
    return;
  }
  if (!['tabs', 'status', 'read', 'ask'].includes(command)) throw new Error('Unknown command. See --help.');
  if (input.length && command !== 'ask') throw new Error('Only ask takes a prompt.');

  const { bridge, browser, gemini } = await loadOpenCLI();
  const routing = values.profile ? { contextId: values.profile } : {};
  const chrome = (chromeMethod, chromeArgs) =>
    bridge.sendCommand('chrome-call', { chromeMethod, chromeArgs, ...routing });
  const options = {
    ...routing, session: 'miya-gemini-web', surface: 'adapter',
    siteSession: 'persistent', windowMode: 'background',
  };
  if (command === 'tabs') {
    const tabs = await chrome('tabs.query', [{ url: 'https://gemini.google.com/*' }]);
    const conversations = new Map();
    for (const { id, url, title, active } of tabs) {
      const canonicalURL = geminiURL(url);
      if (canonicalURL && !conversations.has(canonicalURL)) {
        conversations.set(canonicalURL, { id, url: canonicalURL, title, active });
      }
    }
    return [...conversations.values()];
  }

  let url = geminiURL(values.url);
  let tabId;
  if (values.tab !== undefined) {
    tabId = Number(values.tab);
    if (!Number.isSafeInteger(tabId) || tabId <= 0) throw new Error('--tab must be a Chrome tab ID.');
    const tab = await chrome('tabs.get', [tabId]);
    const tabURL = geminiURL(tab?.url);
    if (!tabURL) throw new Error('The specified tab is not a Gemini Web page.');
    if (values.url !== undefined && url !== tabURL) {
      throw new Error('The specified tab no longer has the expected Gemini conversation open.');
    }
    url = tabURL;
  }
  if (command === 'ask' && !url && values.tab === undefined) {
    url = 'https://gemini.google.com/app';
  }
  const startingNew = isRootURL(url);
  if (command === 'read') {
    if (!isConversationURL(url)) {
      throw new Error('Specify an existing Gemini conversation with --url.');
    }
  } else if (!isConversationURL(url) && !startingNew) {
    throw new Error('Specify a Gemini URL (for example https://gemini.google.com/app) with --url.');
  }
  const timeout = Number(values.timeout);
  if (!Number.isInteger(timeout) || timeout < 10 || timeout > 3600) {
    throw new Error('Timeout must be an integer between 10 and 3600 seconds.');
  }
  let prompt = input.join(' ');
  if (command === 'ask' && !input.length && !process.stdin.isTTY) {
    process.stdin.setEncoding('utf8');
    for await (const chunk of process.stdin) prompt += chunk;
  }
  if (command === 'ask' && !prompt.trim()) throw new Error('A non-empty prompt is required.');

  const runId = randomUUID();
  let released = false;
  const releaseLease = async () => {
    if (released) return;
    released = true;
    bridge.clearDaemonRunContext(runId);
    await bridge.releaseSiteSessionLease({ ...options, runId }).catch(() => {});
  };
  const onSignal = signal => {
    const code = signal === 'SIGINT' ? 130 : 143;
    void releaseLease().finally(() => process.exit(code));
  };
  process.once('SIGTERM', onSignal);
  process.once('SIGINT', onSignal);
  // All requests share one managed page per Chrome profile.
  bridge.setDaemonRunContext({ runId, command: `gemini-web ${command}`, access: 'write' });
  try {
    const tabs = await bridge.sendCommand('tabs', { ...options, op: 'list' });
    let target = startingNew ? undefined : tabs.find(tab => geminiURL(tab.url) === url)?.page;
    let activeURL = url;
    let lockedURL = startingNew ? '' : url;
    if (!target) {
      // Chrome on macOS can foreground a new window over a fullscreen Chrome
      // window even when OpenCLI creates it with focused=false.
      if (process.platform === 'darwin' && tabs.length === 0) {
        const windows = await chrome('windows.getAll', [{ windowTypes: ['normal'] }]);
        if (windows.some(window => window.focused && window.state?.endsWith('fullscreen'))) {
          throw new Error('Chrome is fullscreen and cannot safely open a background Gemini window.');
        }
      }
      const result = await bridge.sendCommandFull('navigate', { ...options, url });
      const openedURL = geminiURL(result.data?.url);
      if (startingNew) {
        if (!result.page || (!isRootURL(openedURL) && !isConversationURL(openedURL))) {
          throw new Error('Gemini did not open a new conversation. Check the OpenCLI Chrome profile and its Gemini sign-in.');
        }
        activeURL = openedURL;
      } else if (!result.page || openedURL !== url) {
        throw new Error('The requested Gemini conversation did not open. Check the OpenCLI Chrome profile and its Gemini sign-in.');
      }
      target = result.page;
    }
    const scoped = { ...options, page: target };
    const page = {
      evaluate: js => {
        const code = browser.buildEvaluateExpression(js);
        const guard = lockedURL
          ? `if (current !== ${JSON.stringify(lockedURL)}) throw new Error('Gemini conversation changed');`
          : `if (current !== ${JSON.stringify(activeURL)} && !/^(?:\\/u\\/\\d+)?\\/(?:app|devmode)(?:\\/[a-zA-Z0-9_-]+)?$/.test(location.pathname.replace(/\\/$/, ''))) throw new Error('Gemini conversation changed');`;
        return bridge.sendCommand('exec', {
          ...scoped,
          code: `(() => {
            const current = location.origin + location.pathname.replace(/\\/$/, '');
            ${guard}
            return (${code});
          })()`,
        });
      },
      nativeType: text => bridge.sendCommand('insert-text', { ...scoped, text }),
      wait: delay => sleep(1000 * (typeof delay === 'number' ? delay : delay.time)),
    };
    let state = await gemini.getGeminiPageState(page);
    for (let attempt = 0; attempt < 10 && !state.canSend && state.isSignedIn !== false; attempt++) {
      await page.wait(0.5);
      state = await gemini.getGeminiPageState(page);
    }
    if (command === 'status') return { tabId, ...state };
    if (command === 'read') return { tabId, url, turns: await gemini.getGeminiVisibleTurns(page) };

    if (!state.canSend || state.isSignedIn === false) throw new Error('The Gemini composer is unavailable. Check Chrome sign-in.');
    const before = await gemini.readGeminiSnapshot(page);
    if (before.isGenerating) throw new Error('Gemini is already responding in this tab.');
    if (before.composerHasText) throw new Error('The Gemini composer has a draft. Clear it or use another tab.');
    const start = Date.now();
    try {
      await gemini.sendGeminiMessage(page, prompt);
      const submitted = await gemini.waitForGeminiSubmission(page, before, timeout);
      if (startingNew) {
        const submittedURL = geminiURL(submitted?.snapshot?.url);
        if (isConversationURL(submittedURL)) {
          lockedURL = submittedURL;
        }
      }
      const remaining = Math.max(0, timeout - Math.ceil((Date.now() - start) / 1000));
      const response = submitted && await gemini.waitForGeminiResponse(page, submitted, prompt, remaining);
      if (!response) throw new Error('Timed out waiting for a completed Gemini reply.');
      let finalURL = lockedURL;
      if (!isConversationURL(finalURL)) {
        for (let attempt = 0; attempt < 10; attempt++) {
          const current = geminiURL(await page.evaluate('window.location.href'));
          if (isConversationURL(current)) {
            finalURL = current;
            break;
          }
          await page.wait(0.5);
        }
      }
      if (!isConversationURL(finalURL)) {
        throw new Error('Gemini did not assign a conversation URL.');
      }
      return { tabId, url: finalURL, response };
    } catch (error) {
      throw new Error(`${error.message} Check gemini-web read before sending again. The prompt may have been submitted.`);
    }
  } finally {
    process.off('SIGTERM', onSignal);
    process.off('SIGINT', onSignal);
    await releaseLease();
  }
}

try {
  const result = await main();
  if (result !== undefined) console.log(JSON.stringify(result));
} catch (error) {
  console.error(`gemini-web: ${error.message}`);
  process.exitCode = 1;
}
