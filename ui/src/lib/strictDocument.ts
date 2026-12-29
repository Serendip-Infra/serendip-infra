// xterm makes <style> elements, and a style attribute for each RGB colour. The
// console's CSP (style-src 'self') blocks both. Given this as its
// documentOverride, xterm gets stand-ins that use constructed style sheets and
// CSSOM, which the CSP allows (spec 035 T030, ADR 0012's amendment).

function setAttribute(this: HTMLElement, name: string, value: string) {
  if (name === "style") this.style.cssText = value;
  else Element.prototype.setAttribute.call(this, name, value);
}

export function strictDocument(doc: Document = document): Document {
  const createElement = (tag: string, options?: ElementCreationOptions): HTMLElement => {
    if (tag !== "style") {
      const el = doc.createElement(tag, options);
      if (tag === "span") el.setAttribute = setAttribute;
      return el;
    }
    // Stands where the <style> would be; its text goes to a constructed sheet.
    const el = doc.createElement("i");
    el.hidden = true;
    const sheet = new CSSStyleSheet();
    doc.adoptedStyleSheets = [...doc.adoptedStyleSheets, sheet];
    Object.defineProperty(el, "textContent", { set: (css: string) => sheet.replaceSync(css) });
    el.remove = () => {
      doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((s) => s !== sheet);
      Element.prototype.remove.call(el);
    };
    return el;
  };
  return new Proxy(doc, {
    get(target, key) {
      if (key === "createElement") return createElement;
      const v: unknown = Reflect.get(target, key, target);
      return typeof v === "function" ? v.bind(target) : v;
    },
    set: (target, key, value) => Reflect.set(target, key, value, target),
  });
}
