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
  window.miya = Object.freeze({
    theme:initial.theme, locale:initial.locale,
    get data(){ return data; },
    resize: height => send('resize', Math.round(height)),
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
