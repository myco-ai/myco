import { useEffect, useRef, useState } from "react";
import { Check, Pencil, Plus, Upload } from "lucide-react";
import { ConfirmDialog, Modal } from "@/app/dialogs";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { CUSTOM_PREFIX, PALETTES, previewCustomCss, starterCss, usePalette, type CustomTheme } from "@/lib/palette";

/*
 * Settings › 外观 › 配色: the built-in palettes as small windows in their
 * own colours (light or dark, as the App is now), the person's own CSS
 * themes after them, and "New theme". A click applies at once. A custom
 * theme opens in an editor (name, CSS, an imported .css file), shown live
 * while it is edited; Cancel puts back what was there.
 */
export function PalettePicker() {
  const { id, customs, choose, save, remove } = usePalette();
  const [editing, setEditing] = useState<{ theme?: CustomTheme } | null>(null);
  return (
    <>
      <div className="pal-grid" role="radiogroup" aria-label={L("配色", "Colour theme")}>
        {PALETTES.map((p) => (
          <PaletteCard key={p.id} pal={p.id} name={L(p.zh, p.en)} on={id === p.id} onPick={() => choose(p.id)} />
        ))}
        {customs.map((t) => (
          <PaletteCard key={t.id} pal="custom" name={t.name} on={id === CUSTOM_PREFIX + t.id} onPick={() => choose(CUSTOM_PREFIX + t.id)}
            onEdit={() => setEditing({ theme: t })} />
        ))}
        <button type="button" className="pal-card pal-new" onClick={() => setEditing({})}>
          <span className="pal-swatch pal-swatch-new" aria-hidden><Plus /></span>
          <span className="pal-name">{L("自定义 CSS", "Custom CSS")}</span>
        </button>
      </div>
      {editing && (
        <ThemeEditor theme={editing.theme} onClose={() => setEditing(null)}
          onSave={(t) => { save(t); setEditing(null); }}
          onRemove={editing.theme ? () => { remove(editing.theme!.id); setEditing(null); } : undefined} />
      )}
    </>
  );
}

function PaletteCard({ pal, name, on, onPick, onEdit }: { pal: string; name: string; on: boolean; onPick: () => void; onEdit?: () => void }) {
  return (
    <div className={cn("pal-card", on && "is-on")}>
      <button type="button" className="pal-pick" role="radio" aria-checked={on} onClick={onPick} title={name}>
        {pal === "custom" ? (
          <span className="pal-swatch pal-swatch-css" aria-hidden><code>{"{ }"}</code></span>
        ) : (
          <span className="pal-swatch" data-pal={pal} aria-hidden>
            <span className="pal-sw-side" />
            <span className="pal-sw-main">
              <span className="pal-sw-line is-fg" />
              <span className="pal-sw-line is-muted" />
              <span className="pal-sw-bubble" />
              <span className="pal-sw-dot" />
            </span>
          </span>
        )}
        <span className="pal-name">{on && <Check aria-hidden />}{name}</span>
      </button>
      {onEdit && (
        <button type="button" className="pal-edit" onClick={onEdit} aria-label={L(E`编辑「${name}」`, E`Edit “${name}”`)} title={L("编辑", "Edit")}>
          <Pencil />
        </button>
      )}
    </div>
  );
}

function ThemeEditor({ theme, onClose, onSave, onRemove }: {
  theme?: CustomTheme; onClose: () => void; onSave: (t: { id?: string; name: string; css: string }) => void; onRemove?: () => void;
}) {
  const [name, setName] = useState(theme?.name || L("我的主题", "My theme"));
  const [css, setCss] = useState(() => theme?.css ?? starterCss(
    L("我的主题：改下面的颜色。第一段是浅色，第二段是深色（外观选「深色」或系统是深色时）。", "My theme: change the colours below. The first block is light, the second dark (when Appearance is Dark, or the system is)."),
    L("也可以写任何 CSS，比如换字体：", "Any CSS works too, e.g. another font:")));
  const [asking, setAsking] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  // Shown while edited; put back on close.
  useEffect(() => { previewCustomCss(css); }, [css]);
  useEffect(() => () => previewCustomCss(null), []);
  const importFile = (f: File | undefined) => {
    if (!f) return;
    void f.text().then((t) => {
      setCss(t.slice(0, 200_000));
      if (!theme && name === L("我的主题", "My theme")) setName(f.name.replace(/\.css$/i, "").slice(0, 60));
    });
  };
  return (
    <Modal open onOpenChange={(o) => { if (!o) onClose(); }} wide className="pal-editor"
      title={theme ? L("编辑主题", "Edit theme") : L("新建主题", "New theme")}
      description={L("用 CSS 改 App 的样子：改颜色变量就能换配色，也能写任何 CSS。编辑时就能看到效果，只保存在这台电脑上。",
        "Change how the App looks with CSS: the colour variables give it a new palette, and any CSS works. You see it as you edit; it is kept on this computer only.")}>
      <label className="app-field"><span className="app-field-label">{L("名称", "Name")}</span>
        <input className="app-input" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} data-testid="theme-name" />
      </label>
      <div className="app-field">
        <span className="app-field-label pal-css-label">
          CSS
          <button type="button" className="pal-import" onClick={() => file.current?.click()}>
            <Upload />{L("导入 .css 文件", "Import a .css file")}
          </button>
          <input ref={file} type="file" accept=".css,text/css" hidden onChange={(e) => { importFile(e.target.files?.[0]); e.target.value = ""; }} />
        </span>
        <textarea className="app-input pal-css" value={css} onChange={(e) => setCss(e.target.value)} spellCheck={false}
          aria-label="CSS" data-testid="theme-css" maxLength={200_000} />
      </div>
      <div className="app-modal-actions">
        {onRemove && <button type="button" className="app-btn app-btn-danger-quiet pal-remove" onClick={() => setAsking(true)}>{L("删除", "Delete")}</button>}
        <button type="button" className="app-btn" onClick={onClose}>{L("取消", "Cancel")}</button>
        <button type="button" className="app-btn app-btn-primary" onClick={() => onSave({ id: theme?.id, name, css })}>{L("保存并使用", "Save and use")}</button>
      </div>
      {onRemove && (
        <ConfirmDialog open={asking} onOpenChange={setAsking} title={L("删除这个主题？", "Delete this theme?")} subject={name}
          description={L("用着它的话，会换回默认配色。", "If it is in use, the App goes back to the default palette.")}
          confirmLabel={L("删除", "Delete")} onConfirm={onRemove} />
      )}
    </Modal>
  );
}
