((initial) => {
  let {data,revision} = initial;
  const listeners = new Map();
  const send = (action, data, name) => parent.postMessage({action,data,name}, '*');
  const notify = (name, value) => {
    for (const fn of listeners.get(name) || []) fn(value);
  };
  addEventListener('message', e => {
    if (e.source !== parent || !e.data) return;
    if (e.data.kind === 'error') notify('error', 'Unable to deliver UI event');
    if (e.data.kind === 'update' && e.data.revision > revision) {
      revision = e.data.revision;
      data = e.data.data;
      notify('update', data);
    }
  });
  // The root box can shrink below the viewport; scrollHeight alone cannot.
  // Include overflowing content only when it actually exceeds the viewport.
  let observer, manual = false, last = 0, previous = 0;
  let width = 0, viewport = 0, feedback = 0, sentAt = 0;
  function measure() {
    if (manual || !innerWidth || !innerHeight) return;
    const root = document.documentElement;
    let height = Math.ceil(root.getBoundingClientRect().height);
    if (root.scrollHeight > root.clientHeight) height = Math.max(height, root.scrollHeight);
    if (!height && !last) return; // No in-flow content, e.g. a fixed canvas.
    height = Math.max(80, height);
    if (height === last) return;

    // Allow vh-based layouts to settle, but bound resize feedback for pages
    // such as "100vh + footer" or opposing height media queries.
    const now = performance.now();
    const responding = innerWidth === width && innerHeight !== viewport && now - sentAt < 250;
    feedback = responding ? feedback + 1 : 0;
    width = innerWidth;
    viewport = innerHeight;
    // Prefer the taller slot when two measurements keep alternating.
    if (feedback > 12 || (feedback >= 3 && height === previous && height < last)) return;
    sentAt = now;
    previous = last;
    last = height;
    send('resize', height);
  }
  addEventListener('DOMContentLoaded', () => {
    if (manual) return;
    observer = new ResizeObserver(measure);
    observer.observe(document.documentElement);
    if (document.body) observer.observe(document.body);
    measure();
  }, {once:true});
  window.miya = Object.freeze({
    theme:initial.theme, locale:initial.locale,
    get data(){ return data; },
    resize(height) {
      height = Math.round(height);
      if (!Number.isFinite(height) || height <= 0) return;
      manual = true;
      observer?.disconnect();
      send('resize', height);
    },
    submit: value => send('submit', value),
    close: () => send('close'),
    emit: (name,value) => send('emit',value,name),
    on(name,fn) {
      if (!listeners.has(name)) listeners.set(name,new Set());
      const set = listeners.get(name);
      set.add(fn);
      return () => set.delete(fn);
    }
  });
})
