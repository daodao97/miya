// Only this host document knows the callback capability. The child has an
// opaque origin, no native bindings, and no access to this document.
const frame = document.querySelector('iframe');
let pending = Promise.resolve(), count = 0, latest;
function push() {
  if (latest) frame.contentWindow.postMessage(latest, '*');
}
frame.addEventListener('load', push);
const stream = new EventSource('updates');
stream.onmessage = e => { latest = JSON.parse(e.data); push(); };
addEventListener('message', e => {
  if (e.source !== frame.contentWindow || e.origin !== 'null' || count >= 32) return;
  const msg = e.data;
  if (!msg || !['submit','close','resize','emit'].includes(msg.action)) return;
  const body = JSON.stringify({action:msg.action, name:msg.name, data:msg.data});
  if (body.length > 70000) return;
  count++;
  pending = pending.then(async () => {
    try {
      const res = await fetch('event', {method:'POST', credentials:'omit',
        headers:{'Content-Type':'application/json','X-Miya-UI':'1'}, body});
      if (!res.ok) throw Error();
    } catch {
      frame.contentWindow.postMessage({kind:'error'}, '*');
    } finally { count--; }
  });
});
