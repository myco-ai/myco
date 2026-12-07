/** A web link in text (a pasted address, or shared words around one),
 *  trimmed of the punctuation after it; "" when there is none. The hub
 *  normalizes and dedups it (internal/readlater). */
export function findLink(text: string): string {
  const m = /\bhttps?:\/\/[^\s<>"'“”‘’（）【】]+/i.exec(text);
  if (m) return m[0].replace(/[.,;:!?。，；：！？)\]}》」]+$/, "");
  const t = text.trim();
  return /^[^\s/@]+\.[a-z]{2,}(\/\S*)?$/i.test(t) ? t : "";
}
