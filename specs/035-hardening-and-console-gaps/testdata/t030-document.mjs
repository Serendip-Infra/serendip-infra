// Spec 035 T030: xterm under the console's CSP (style-src 'self'), plan decision
// 16's first way. xterm makes three <style> elements and writes a style attribute
// for each RGB colour; the CSP blocks both. Given this document as its
// `documentOverride`, xterm gets stand-ins that use constructed style sheets and
// CSSOM, which the CSP allows. T033 moves this into the console.

const setStyleAttribute = function (name, value) {
  if (name === "style") this.style.cssText = value;
  else Element.prototype.setAttribute.call(this, name, value);
};

export function strictDocument(doc = document) {
  const createElement = (tag, options) => {
    if (tag !== "style") {
      const el = doc.createElement(tag, options);
      if (tag === "span") el.setAttribute = setStyleAttribute;
      return el;
    }
    // Stands where the <style> would be; its text goes to a constructed sheet.
    const el = doc.createElement("i");
    el.hidden = true;
    const sheet = new CSSStyleSheet();
    doc.adoptedStyleSheets = [...doc.adoptedStyleSheets, sheet];
    Object.defineProperty(el, "textContent", { set: (css) => sheet.replaceSync(css) });
    el.remove = () => {
      doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((s) => s !== sheet);
      Element.prototype.remove.call(el);
    };
    return el;
  };
  return new Proxy(doc, {
    get(target, key) {
      if (key === "createElement") return createElement;
      const v = Reflect.get(target, key, target);
      return typeof v === "function" ? v.bind(target) : v;
    },
    set: (target, key, value) => Reflect.set(target, key, value, target),
  });
}

// xterm 6.0.0 ignores its documentOverride in two places. The first is fixed in
// 6.1.0-beta.340 (CoreBrowserTerminal.ts), the second isn't (DomRenderer.ts).
// Each must match exactly once, so another version stops the build.
const FIXES = [
  [`this._document??typeof window<"u"?window.document:null`, `this._document??(typeof window<"u"?window.document:null)`],
  [`createInstance(Vt,document)`, `createInstance(Vt,this._document)`],
];
export function fixXterm(code) {
  for (const [from, to] of FIXES) {
    if (code.split(from).length !== 2) throw new Error(`xterm: expected exactly one ${from}`);
    code = code.replace(from, () => to);
  }
  return code;
}
