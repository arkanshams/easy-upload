import { useMemo } from "react";
import DOMPurify from "dompurify";
import { marked } from "marked";

export default function Markdown({ source }: { source: string }) {
  const html = useMemo(() => DOMPurify.sanitize(marked.parse(source, { async: false }), { FORBID_TAGS: ["style", "form", "input", "button"], FORBID_ATTR: ["style", "id", "class"] }), [source]);
  return <article className="markdown" dir="auto" dangerouslySetInnerHTML={{ __html: html }}
    onClick={(e) => { const a = (e.target as Element).closest("a"); if (a) { e.preventDefault(); if (/^https?:/.test(a.href)) window.open(a.href, "_blank", "noopener"); } }} />;
}
