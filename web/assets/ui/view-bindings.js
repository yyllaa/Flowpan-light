(function () {
  "use strict";
  window.FlowpanViewBindings = function (vm, fields, methods) {
    const view = {};
    for (const key of fields) Object.defineProperty(view, key, {
      enumerable: true, get: () => vm[key], set: value => { vm[key] = value; },
    });
    for (const key of methods) view[key] = (...args) => vm[key](...args);
    return view;
  };
})();
