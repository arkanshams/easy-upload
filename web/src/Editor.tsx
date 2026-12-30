import { useEffect, useRef } from "react";
import { basicSetup } from "codemirror";
import { indentWithTab } from "@codemirror/commands";
import { HighlightStyle, LanguageDescription, syntaxHighlighting } from "@codemirror/language";
import { languages } from "@codemirror/language-data";
import { Compartment, EditorState } from "@codemirror/state";
import { EditorView, keymap } from "@codemirror/view";
import { tags as t } from "@lezer/highlight";

const look = EditorView.theme({
  "&": { height: "100%", fontSize: "13.500px", backgroundColor: "var(--panel)", color: "var(--ink)" },
  ".cm-scroller": { fontFamily: "var(--mono)", lineHeight: "1.650" },
  ".cm-gutters": { backgroundColor: "var(--panel)", color: "var(--soft)", border: "none" },
  ".cm-activeLine, .cm-activeLineGutter": { backgroundColor: "var(--hover)" },
  ".cm-cursor": { borderLeftColor: "var(--ink)", borderLeftWidth: "2px" },
  "&.cm-focused": { outline: "none" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground": { backgroundColor: "var(--pick) !important" },
  ".cm-panels": { backgroundColor: "var(--ground)", color: "var(--ink)" },
  ".cm-textfield": { backgroundColor: "var(--panel)", border: "1px solid var(--line)" },
  ".cm-button": { backgroundImage: "none", backgroundColor: "var(--hover)", border: "1px solid var(--line)" },
  ".cm-tooltip": { backgroundColor: "var(--panel)", border: "1px solid var(--line)" },
});
const colours = HighlightStyle.define([
  { tag: [t.keyword, t.operatorKeyword, t.modifier, t.tagName], color: "var(--c-key)" },
  { tag: [t.string, t.special(t.string), t.regexp], color: "var(--c-str)" },
  { tag: [t.number, t.bool, t.null, t.atom], color: "var(--c-num)" },
  { tag: [t.comment, t.meta], color: "var(--soft)", fontStyle: "italic" },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.className, t.typeName], color: "var(--c-fn)" },
  { tag: [t.propertyName, t.attributeName], color: "var(--c-prop)" },
  { tag: t.heading, color: "var(--c-key)", fontWeight: "600" },
  { tag: t.link, textDecoration: "underline" }, { tag: t.strong, fontWeight: "600" }, { tag: t.emphasis, fontStyle: "italic" },
]);

/** CodeMirror turns every line ending into \n unless told which one the file uses. */
const ending = (s: string) => (s.includes("\r\n") && !/(^|[^\r])\n/.test(s) ? "\r\n" : "\n");

export default function Editor({ name, initial, onChange, onSave }: { name: string; initial: string; onChange: (s: string) => void; onSave: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const cb = useRef({ onChange, onSave });
  cb.current = { onChange, onSave };
  useEffect(() => {
    const lang = new Compartment();
    const view = new EditorView({
      parent: box.current!,
      state: EditorState.create({
        doc: initial,
        extensions: [
          EditorState.lineSeparator.of(ending(initial)),
          keymap.of([{ key: "Mod-s", preventDefault: true, run: () => { cb.current.onSave(); return true; } }, indentWithTab]),
          basicSetup, look, syntaxHighlighting(colours), lang.of([]), EditorView.perLineTextDirection.of(true),
          EditorView.contentAttributes.of({ "aria-label": `Contents of ${name}` }),
          EditorView.updateListener.of((u) => { if (u.docChanged) cb.current.onChange(u.state.sliceDoc()); }),
        ],
      }),
    });
    let live = true;
    void LanguageDescription.matchFilename(languages, name)?.load().then((l) => { if (live) view.dispatch({ effects: lang.reconfigure(l) }); });
    return () => { live = false; view.destroy(); };
  }, [name, initial]);
  return <div className="editor" ref={box} />;
}
