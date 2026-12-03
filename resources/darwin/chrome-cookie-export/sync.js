importScripts('cookies.js');

const hostName = 'com.daodao.miya.cookies';
const syncAlarm = 'miya-chrome-cookie-sync';
let running = false;

// A native port keeps the worker alive while Miya writes the snapshot.
function nativeSync(message) {
  return new Promise((resolve, reject) => {
    const port = chrome.runtime.connectNative(hostName);
    const timeout = setTimeout(() => {
      port.disconnect();
      reject(new Error('sync timeout'));
    }, 175000);
    port.onMessage.addListener((response) => {
      clearTimeout(timeout);
      resolve(response);
      port.disconnect();
    });
    port.onDisconnect.addListener(() => {
      clearTimeout(timeout);
      reject(new Error(chrome.runtime.lastError?.message || 'native host disconnected'));
    });
    port.postMessage(message);
  });
}

async function restoreAlarm() {
  const {syncAuthorized} = await chrome.storage.local.get('syncAuthorized');
  if (syncAuthorized && !(await chrome.alarms.get(syncAlarm))) {
    await chrome.alarms.create(syncAlarm, {periodInMinutes: 1});
  }
}

async function syncCookies() {
  if (running) return;
  running = true;
  try {
    const {syncAuthorized, syncProfile} = await chrome.storage.local.get(['syncAuthorized', 'syncProfile']);
    if (!syncAuthorized || !syncProfile || !(await chrome.permissions.contains(syncPermission))) return;
    const check = await chrome.runtime.sendNativeMessage(hostName, {action: 'check', profile: syncProfile});
    if (check.status !== 'due' || !check.token) return;
    const cookies = transferableCookies(await chrome.cookies.getAll({}));
    if (!(await chrome.permissions.contains(syncPermission))) return;
    await nativeSync({action: 'sync', profile: syncProfile, token: check.token, cookies});
  } finally {
    running = false;
  }
}

async function authorizeSync() {
  if (!(await chrome.permissions.contains(syncPermission))) return {status: 'invalid'};
  let {syncProfile} = await chrome.storage.local.get('syncProfile');
  if (!syncProfile) {
    syncProfile = crypto.randomUUID();
    await chrome.storage.local.set({syncProfile});
  }
  const result = await chrome.runtime.sendNativeMessage(hostName, {action: 'authorize', profile: syncProfile});
  if (result.status === 'connected') {
    await chrome.storage.local.set({syncAuthorized: true});
    await restoreAlarm();
    syncCookies().catch(() => {});
  }
  return result;
}

async function revokeSync() {
  await chrome.storage.local.remove('syncAuthorized');
  await chrome.alarms.clear(syncAlarm);
  return {status: 'revoked'};
}

chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
  if (sender.id !== chrome.runtime.id || sender.url !== chrome.runtime.getURL('popup.html')) return false;
  const action = request.action === 'authorizeSync' ? authorizeSync : request.action === 'revokeSync' ? revokeSync : null;
  if (!action) return false;
  action().then(sendResponse, () => sendResponse({status: 'offline'}));
  return true;
});

chrome.alarms.onAlarm.addListener((alarm) => {
  if (alarm.name === syncAlarm) syncCookies().catch(() => {});
});
chrome.permissions.onRemoved.addListener(() => {
  chrome.permissions.contains(syncPermission).then((allowed) => {
    if (!allowed) return revokeSync();
  }).catch(() => {});
});

chrome.runtime.onStartup.addListener(() => { restoreAlarm().catch(() => {}); });
chrome.runtime.onInstalled.addListener(() => { restoreAlarm().catch(() => {}); });
restoreAlarm().catch(() => {});
