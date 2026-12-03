const message = (key) => chrome.i18n.getMessage(key);

document.documentElement.lang = chrome.i18n.getUILanguage();

const syncButton = document.querySelector('#sync');
const disconnectButton = document.querySelector('#disconnect');
const syncStatus = document.querySelector('#sync-status');
syncButton.textContent = message('authorizeSync');
disconnectButton.textContent = message('revokeSync');
document.querySelector('#sync-notice').textContent = message('syncNotice');

async function showSyncPermission() {
  const {syncAuthorized} = await chrome.storage.local.get('syncAuthorized');
  disconnectButton.hidden = !syncAuthorized && !(await chrome.permissions.contains(syncPermission));
}

syncButton.addEventListener('click', async () => {
  syncButton.disabled = true;
  syncStatus.textContent = '';
  try {
    if (!(await chrome.permissions.request(syncPermission))) {
      syncStatus.textContent = message('permissionDenied');
      return;
    }
    const result = await chrome.runtime.sendMessage({action: 'authorizeSync'});
    const labels = {
      connected: 'syncConnected',
      offline: 'syncOffline',
      disabled: 'syncDisabled',
      other_profile: 'syncOtherProfile',
    };
    syncStatus.textContent = message(labels[result.status] || 'syncFailure');
  } catch {
    syncStatus.textContent = message('syncFailure');
  } finally {
    syncButton.disabled = false;
    await showSyncPermission();
  }
});

disconnectButton.addEventListener('click', async () => {
  try {
    await chrome.runtime.sendMessage({action: 'revokeSync'});
    await chrome.permissions.remove(syncPermission);
    syncStatus.textContent = message('syncRevoked');
    await showSyncPermission();
  } catch {
    syncStatus.textContent = message('syncFailure');
  }
});

showSyncPermission().catch(() => {});
