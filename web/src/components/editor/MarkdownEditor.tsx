import { autocompletion, type CompletionContext, type CompletionResult } from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { EditorState } from "@codemirror/state";
import { EditorView, keymap, placeholder as cmPlaceholder } from "@codemirror/view";
import {
  Bold,
  CheckSquare,
  Code2,
  Columns2,
  Eye,
  FileCode2,
  Heading2,
  ImagePlus,
  Italic,
  Maximize2,
  Minimize2,
  Quote,
  RefreshCw,
  Table2,
  X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { attachmentsApi } from "@/api/attachments";
import { Button, toast } from "@/components/ui";
import { useT } from "@/i18n";
import { cn } from "@/lib/cn";
import { MarkdownRenderer } from "./MarkdownRenderer";

export type EditorViewMode = "source" | "split" | "preview";

interface PendingUpload {
  id: string;
  file: File;
  placeholderToken: string;
  status: "uploading" | "error";
  error?: string;
}

export interface MarkdownEditorProps {
  value: string;
  onChange: (value: string) => void;
  onSave?: () => void;
  onAttachmentUploaded?: (attachmentId: string) => void;
  knownTags?: string[];
  initialMode?: EditorViewMode;
  placeholder?: string;
  minHeightClass?: string;
  saveLabel?: string;
  saving?: boolean;
  showSaveButton?: boolean;
}

const SLASH_ITEMS = [
  { label: "/h1", detail: "Heading 1", apply: "# " },
  { label: "/h2", detail: "Heading 2", apply: "## " },
  { label: "/todo", detail: "Task checkbox", apply: "- [ ] " },
  { label: "/code", detail: "Fenced code block", apply: "```ts\n\n```" },
  { label: "/quote", detail: "Blockquote", apply: "> " },
  { label: "/table", detail: "GFM Table", apply: "| Column 1 | Column 2 |\n| --- | --- |\n| Cell 1 | Cell 2 |\n" },
  { label: "/hr", detail: "Divider", apply: "\n---\n" },
];

export function buildMarkdownTable(rows: number, cols: number): string {
  const safeRows = Math.max(1, Math.min(rows, 10));
  const safeCols = Math.max(1, Math.min(cols, 8));
  const header = `| ${Array.from({ length: safeCols }, (_, i) => `Col ${i + 1}`).join(" | ")} |`;
  const sep = `| ${Array.from({ length: safeCols }, () => "---").join(" | ")} |`;
  const body = Array.from({ length: safeRows }, () => `| ${Array.from({ length: safeCols }, () => " ").join(" | ")} |`).join("\n");
  return `\n${header}\n${sep}\n${body}\n`;
}

export function MarkdownEditor({
  value,
  onChange,
  onSave,
  onAttachmentUploaded,
  knownTags = [],
  initialMode = "split",
  placeholder,
  minHeightClass = "min-h-[200px]",
  saveLabel,
  saving = false,
  showSaveButton = true,
}: MarkdownEditorProps) {
  const t = useT();
  const [mode, setMode] = useState<EditorViewMode>(initialMode);
  const [mobileTab, setMobileTab] = useState<"edit" | "preview">("edit");
  const [focusMode, setFocusMode] = useState(false);
  const [tablePopoverOpen, setTablePopoverOpen] = useState(false);
  const [tableRows, setTableRows] = useState(2);
  const [tableCols, setTableCols] = useState(3);
  const [uploads, setUploads] = useState<PendingUpload[]>([]);
  const [kbOffset, setKbOffset] = useState(0);
  const [editorFocused, setEditorFocused] = useState(false);

  const cmHostRef = useRef<HTMLDivElement | null>(null);
  const cmViewRef = useRef<EditorView | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const onChangeRef = useRef(onChange);
  const onSaveRef = useRef(onSave);
  const knownTagsRef = useRef(knownTags);
  const composingRef = useRef(false);
  const justEndedCompositionRef = useRef(false);

  onChangeRef.current = onChange;
  onSaveRef.current = onSave;
  knownTagsRef.current = knownTags;

  const insertSnippet = useCallback((prefix: string, suffix = "", fallbackText = "") => {
    const view = cmViewRef.current;
    if (!view) return;
    const { from, to } = view.state.selection.main;
    const selected = view.state.sliceDoc(from, to) || fallbackText;
    const inserted = `${prefix}${selected}${suffix}`;
    view.dispatch({
      changes: { from, to, insert: inserted },
      selection: { anchor: from + prefix.length + selected.length },
    });
    view.focus();
  }, []);

  const uploadSingleFile = useCallback(
    async (file: File, existingId?: string) => {
      const view = cmViewRef.current;
      const uploadId = existingId ?? crypto.randomUUID();
      const token = `<!-- mokki-upload:${uploadId} -->`;

      if (!existingId && view) {
        const pos = view.state.selection.main.head;
        view.dispatch({
          changes: { from: pos, to: pos, insert: `\n${token}\n` },
        });
      }

      setUploads((prev) => {
        const filtered = prev.filter((u) => u.id !== uploadId);
        return [...filtered, { id: uploadId, file, placeholderToken: token, status: "uploading" }];
      });

      try {
        const res = await attachmentsApi.upload(file);
        const att = res.data;
        const isImg = att.mimeType.startsWith("image/");
        const mdRef = isImg
          ? `![${att.filename}](/api/v1/attachments/${att.id}/content)`
          : `[${att.filename}](/api/v1/attachments/${att.id}/content)`;

        const currentView = cmViewRef.current;
        if (currentView) {
          const docStr = currentView.state.doc.toString();
          const idx = docStr.indexOf(token);
          if (idx !== -1) {
            currentView.dispatch({
              changes: { from: idx, to: idx + token.length, insert: mdRef },
            });
          } else {
            const end = currentView.state.doc.length;
            currentView.dispatch({ changes: { from: end, to: end, insert: `\n${mdRef}\n` } });
          }
        }
        onAttachmentUploaded?.(att.id);
        setUploads((prev) => prev.filter((u) => u.id !== uploadId));
      } catch (err) {
        setUploads((prev) =>
          prev.map((u) =>
            u.id === uploadId
              ? { ...u, status: "error", error: err instanceof Error ? err.message : "Upload error" }
              : u,
          ),
        );
        toast.error(t("editor.uploadFailed", { name: file.name }));
      }
    },
    [onAttachmentUploaded, t],
  );

  const removeFailedUpload = useCallback((upload: PendingUpload) => {
    const view = cmViewRef.current;
    if (view) {
      const docStr = view.state.doc.toString();
      const idx = docStr.indexOf(upload.placeholderToken);
      if (idx !== -1) {
        view.dispatch({ changes: { from: idx, to: idx + upload.placeholderToken.length, insert: "" } });
      }
    }
    setUploads((prev) => prev.filter((u) => u.id !== upload.id));
  }, []);

  // Mobile visualViewport keyboard docking & Bottom Tab Bar mutual exclusion
  useEffect(() => {
    const root = document.documentElement;
    const isKeyboardActive = editorFocused || kbOffset > 80;
    root.classList.toggle("mokki-keyboard-open", isKeyboardActive);
    root.setAttribute("data-keyboard-open", isKeyboardActive ? "true" : "false");
    root.style.setProperty("--editor-kb-offset", `${kbOffset}px`);
    return () => {
      root.classList.remove("mokki-keyboard-open");
      root.setAttribute("data-keyboard-open", "false");
      root.style.setProperty("--editor-kb-offset", "0px");
    };
  }, [editorFocused, kbOffset]);

  useEffect(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const updateOffset = () => {
      const offset = Math.max(0, window.innerHeight - vv.height - vv.offsetTop);
      setKbOffset(offset > 40 ? offset : 0);
    };
    vv.addEventListener("resize", updateOffset);
    vv.addEventListener("scroll", updateOffset);
    return () => {
      vv.removeEventListener("resize", updateOffset);
      vv.removeEventListener("scroll", updateOffset);
    };
  }, []);

  // Initialize CodeMirror 6 surface
  useEffect(() => {
    const host = cmHostRef.current;
    if (!host) return;

    const completionSource = (context: CompletionContext): CompletionResult | null => {
      if (composingRef.current) return null;

      // Slash commands
      const slashMatch = context.matchBefore(/(?:^|\s)\/[a-z0-9]*$/i);
      if (slashMatch) {
        const start = slashMatch.text.startsWith("/") ? slashMatch.from : slashMatch.from + 1;
        return {
          from: start,
          options: SLASH_ITEMS.map((item) => ({
            label: item.label,
            detail: item.detail,
            apply: item.apply,
          })),
        };
      }

      // #tag completion
      const tagMatch = context.matchBefore(/#[\p{L}\p{N}_/-]*$/u);
      if (tagMatch && knownTagsRef.current.length > 0) {
        return {
          from: tagMatch.from,
          options: knownTagsRef.current.map((tag) => ({
            label: `#${tag}`,
            apply: `#${tag} `,
          })),
        };
      }

      return null;
    };

    const customKeymap = keymap.of([
      {
        key: "Mod-b",
        run: () => {
          insertSnippet("**", "**", "bold");
          return true;
        },
      },
      {
        key: "Mod-i",
        run: () => {
          insertSnippet("*", "*", "italic");
          return true;
        },
      },
      {
        key: "Mod-k",
        run: () => {
          insertSnippet("[", "](https://)", "link");
          return true;
        },
      },
      {
        key: "Mod-Enter",
        run: () => {
          if (composingRef.current || justEndedCompositionRef.current) return false;
          onSaveRef.current?.();
          return true;
        },
      },
      {
        key: "Enter",
        run: (view) => {
          if (view.composing || composingRef.current || justEndedCompositionRef.current) {
            return false;
          }
          const sel = view.state.selection.main;
          if (!sel.empty) return false;
          const line = view.state.doc.lineAt(sel.head);
          const taskMatch = /^(\s*)([-*+])\s+\[[ xX]\]\s+(.*)$/.exec(line.text);
          if (taskMatch) {
            if (!taskMatch[3]!.trim()) {
              view.dispatch({ changes: { from: line.from, to: line.to, insert: "" } });
              return true;
            }
            view.dispatch({ changes: { from: sel.head, to: sel.head, insert: `\n${taskMatch[1]}${taskMatch[2]} [ ] ` } });
            return true;
          }
          const ulMatch = /^(\s*)([-*+])\s+(.*)$/.exec(line.text);
          if (ulMatch) {
            if (!ulMatch[3]!.trim()) {
              view.dispatch({ changes: { from: line.from, to: line.to, insert: "" } });
              return true;
            }
            view.dispatch({ changes: { from: sel.head, to: sel.head, insert: `\n${ulMatch[1]}${ulMatch[2]} ` } });
            return true;
          }
          return false;
        },
      },
    ]);

    const domHandlers = EditorView.domEventHandlers({
      focus: () => {
        setEditorFocused(true);
      },
      blur: () => {
        setEditorFocused(false);
      },
      compositionstart: () => {
        composingRef.current = true;
      },
      compositionend: () => {
        composingRef.current = false;
        justEndedCompositionRef.current = true;
        requestAnimationFrame(() => {
          justEndedCompositionRef.current = false;
        });
      },
      paste: (event, view) => {
        const dt = event.clipboardData;
        if (!dt) return false;

        // Handle pasted image/files
        const files: File[] = [];
        for (const item of Array.from(dt.items ?? [])) {
          if (item.kind === "file") {
            const f = item.getAsFile();
            if (f) files.push(f);
          }
        }
        if (files.length > 0) {
          event.preventDefault();
          for (const file of files) {
            void uploadSingleFile(file);
          }
          return true;
        }

        // Wrap selected text when pasting an HTTP(S) URL
        const text = dt.getData("text/plain")?.trim();
        const sel = view.state.selection.main;
        if (text && /^https?:\/\/\S+$/i.test(text) && !sel.empty) {
          const selected = view.state.sliceDoc(sel.from, sel.to);
          if (!/^https?:\/\/\S+$/i.test(selected.trim())) {
            event.preventDefault();
            view.dispatch({ changes: { from: sel.from, to: sel.to, insert: `[${selected}](${text})` } });
            return true;
          }
        }
        return false;
      },
      drop: (event) => {
        const files = Array.from(event.dataTransfer?.files ?? []);
        if (files.length === 0) return false;
        event.preventDefault();
        for (const file of files) {
          void uploadSingleFile(file);
        }
        return true;
      },
    });

    const state = EditorState.create({
      doc: value,
      extensions: [
        history(),
        markdown(),
        EditorView.lineWrapping,
        cmPlaceholder(placeholder ?? t("editor.placeholder")),
        autocompletion({ override: [completionSource] }),
        customKeymap,
        keymap.of([...defaultKeymap, ...historyKeymap]),
        domHandlers,
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            onChangeRef.current(update.state.doc.toString());
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent: host });
    cmViewRef.current = view;

    return () => {
      view.destroy();
      cmViewRef.current = null;
    };
    // Intentionally mount CodeMirror once per host lifecycle
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Keep external value synced (e.g., reset after save or conflict accept-server)
  useEffect(() => {
    const view = cmViewRef.current;
    if (!view) return;
    const current = view.state.doc.toString();
    if (current !== value) {
      view.dispatch({
        changes: { from: 0, to: current.length, insert: value },
      });
    }
  }, [value]);

  const handleTaskToggleInPreview = useCallback((taskIndex: number, nextChecked: boolean) => {
    let seen = 0;
    const updated = value.replace(/^(\s*[-*+]\s+\[)([ xX])(\])/gm, (full, pre: string, _cur: string, post: string) => {
      if (seen++ === taskIndex) {
        return `${pre}${nextChecked ? "x" : " "}${post}`;
      }
      return full;
    });
    onChange(updated);
  }, [onChange, value]);

  const hasUploading = uploads.some((u) => u.status === "uploading");

  const toolbarActions = [
    { icon: Heading2, label: "Heading", run: () => insertSnippet("## ", "", "Heading") },
    { icon: Bold, label: "Bold", run: () => insertSnippet("**", "**", "bold") },
    { icon: Italic, label: "Italic", run: () => insertSnippet("*", "*", "italic") },
    { icon: Quote, label: "Quote", run: () => insertSnippet("> ", "", "quote") },
    { icon: CheckSquare, label: "Task", run: () => insertSnippet("- [ ] ", "", "task") },
    { icon: Code2, label: "Code", run: () => insertSnippet("```\n", "\n```", "code") },
  ];

  return (
    <div
      className={cn(
        "glass-card glass-surface flex flex-col overflow-hidden rounded-[var(--radius-md)]",
        focusMode && "fixed inset-3 sm:inset-6 z-[var(--z-backdrop,40)] max-w-5xl mx-auto",
      )}
    >
      {/* Top Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--glass-l2-border,var(--border))] px-3 py-2">
        <div className="flex flex-wrap items-center gap-1">
          {toolbarActions.map(({ icon: Icon, label, run }) => (
            <button
              key={label}
              type="button"
              title={label}
              aria-label={label}
              onMouseDown={(e) => e.preventDefault()}
              onClick={run}
              className="inline-flex size-8 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
            >
              <Icon className="size-4" aria-hidden="true" />
            </button>
          ))}

          {/* Visual Table Builder Trigger */}
          <div className="relative">
            <button
              type="button"
              title={t("editor.table.insert")}
              aria-label={t("editor.table.insert")}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => setTablePopoverOpen((v) => !v)}
              className="inline-flex size-8 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
            >
              <Table2 className="size-4" aria-hidden="true" />
            </button>
            {tablePopoverOpen && (
              <div className="glass-popover glass-surface absolute left-0 top-9 z-30 w-52 rounded-[var(--radius-sm)] p-3 space-y-2.5">
                <p className="text-[12px] font-medium">{t("editor.table.insert")}</p>
                <div className="grid grid-cols-2 gap-2 text-[12px]">
                  <label className="flex flex-col gap-1">
                    <span>{t("editor.table.rows")}</span>
                    <input
                      type="number"
                      min={1}
                      max={10}
                      value={tableRows}
                      onChange={(e) => setTableRows(Number(e.target.value) || 2)}
                      className="h-8 rounded border border-[var(--border)] bg-[var(--card)] px-2 tabular-nums"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span>{t("editor.table.cols")}</span>
                    <input
                      type="number"
                      min={1}
                      max={8}
                      value={tableCols}
                      onChange={(e) => setTableCols(Number(e.target.value) || 2)}
                      className="h-8 rounded border border-[var(--border)] bg-[var(--card)] px-2 tabular-nums"
                    />
                  </label>
                </div>
                <Button
                  size="sm"
                  className="w-full"
                  onClick={() => {
                    insertSnippet(buildMarkdownTable(tableRows, tableCols));
                    setTablePopoverOpen(false);
                  }}
                >
                  {t("common.confirm")}
                </Button>
              </div>
            )}
          </div>

          <button
            type="button"
            title={t("attachments.upload")}
            aria-label={t("attachments.upload")}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => fileInputRef.current?.click()}
            className="inline-flex size-8 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
          >
            <ImagePlus className="size-4" aria-hidden="true" />
          </button>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              const files = Array.from(e.target.files ?? []);
              e.target.value = "";
              for (const f of files) {
                void uploadSingleFile(f);
              }
            }}
          />
        </div>

        <div className="flex items-center gap-1.5">
          {/* Desktop 3-mode switch */}
          <div
            data-testid="editor-mode-toggle"
            className="hidden sm:inline-flex items-center rounded-[var(--radius-sm)] border border-[var(--border)] p-0.5 text-[12px]"
          >
            {(
              [
                { id: "source", icon: FileCode2, label: t("editor.mode.source") },
                { id: "split", icon: Columns2, label: t("editor.mode.split") },
                { id: "preview", icon: Eye, label: t("editor.mode.preview") },
              ] as const
            ).map(({ id, icon: Icon, label }) => (
              <button
                key={id}
                type="button"
                aria-pressed={mode === id}
                onClick={() => setMode(id)}
                className={cn(
                  "inline-flex items-center gap-1 rounded-[var(--radius-xs)] px-2 py-1 font-medium cursor-pointer transition-colors",
                  mode === id
                    ? "bg-[var(--primary)] text-[var(--primary-foreground)]"
                    : "text-[var(--muted-foreground)] hover:text-[var(--foreground)]",
                )}
              >
                <Icon className="size-3.5" aria-hidden="true" />
                <span>{label}</span>
              </button>
            ))}
          </div>

          {/* Mobile 2-tab switch */}
          <div className="inline-flex sm:hidden items-center rounded-[var(--radius-sm)] border border-[var(--border)] p-0.5 text-[12px]">
            <button
              type="button"
              onClick={() => setMobileTab("edit")}
              className={cn(
                "rounded-[var(--radius-xs)] px-2.5 py-1 font-medium cursor-pointer",
                mobileTab === "edit" ? "bg-[var(--primary)] text-[var(--primary-foreground)]" : "text-[var(--muted-foreground)]",
              )}
            >
              {t("editor.mode.source")}
            </button>
            <button
              type="button"
              onClick={() => setMobileTab("preview")}
              className={cn(
                "rounded-[var(--radius-xs)] px-2.5 py-1 font-medium cursor-pointer",
                mobileTab === "preview" ? "bg-[var(--primary)] text-[var(--primary-foreground)]" : "text-[var(--muted-foreground)]",
              )}
            >
              {t("editor.mode.preview")}
            </button>
          </div>

          <button
            type="button"
            title={focusMode ? t("editor.exitFocus") : t("editor.focus")}
            aria-label={focusMode ? t("editor.exitFocus") : t("editor.focus")}
            onClick={() => setFocusMode((v) => !v)}
            className="hidden sm:inline-flex size-8 items-center justify-center rounded-[var(--radius-xs)] text-[var(--muted-foreground)] hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
          >
            {focusMode ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}
          </button>
        </div>
      </div>

      {/* Upload status / retry strip */}
      {uploads.length > 0 && (
        <div className="flex flex-wrap gap-2 border-b border-[var(--border)] bg-[var(--muted)]/40 px-3 py-2 text-[12px]">
          {uploads.map((u) => (
            <div key={u.id} className="inline-flex items-center gap-1.5 rounded-[var(--radius-xs)] border border-[var(--border)] bg-[var(--card)] px-2 py-1">
              <span>{u.status === "uploading" ? t("editor.uploading", { name: u.file.name }) : t("editor.uploadFailed", { name: u.file.name })}</span>
              {u.status === "error" && (
                <>
                  <button
                    type="button"
                    onClick={() => void uploadSingleFile(u.file, u.id)}
                    aria-label={t("editor.retryUpload")}
                    className="inline-flex items-center text-[var(--primary)] hover:underline cursor-pointer"
                  >
                    <RefreshCw className="size-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => removeFailedUpload(u)}
                    aria-label={t("common.delete")}
                    className="inline-flex items-center text-[var(--destructive)] cursor-pointer"
                  >
                    <X className="size-3.5" />
                  </button>
                </>
              )}
            </div>
          ))}
        </div>
      )}

      {/* Editor & Live Split Preview Body */}
      <div
        className={cn(
          "grid flex-1 min-h-0",
          mode === "split" ? "sm:grid-cols-2 sm:divide-x sm:divide-[var(--border)]" : "grid-cols-1",
          minHeightClass,
        )}
      >
        {/* Source Pane */}
        <div
          data-testid="editor-cm-surface"
          className={cn(
            "px-3.5 py-2 overflow-auto",
            mode === "preview" && "sm:hidden",
            mobileTab === "preview" && "hidden sm:block",
          )}
        >
          <div ref={cmHostRef} className="min-h-[160px] w-full" />
        </div>

        {/* Live Preview Pane */}
        <div
          data-testid="editor-preview-pane"
          className={cn(
            "px-4 py-3 overflow-auto bg-[var(--card)]/40",
            mode === "source" && "sm:hidden",
            mobileTab === "edit" && "hidden sm:block",
          )}
        >
          {value.trim() ? (
            <MarkdownRenderer content={value} onTaskToggle={handleTaskToggleInPreview} />
          ) : (
            <p className="text-[13px] text-[var(--muted-foreground)]">{t("editor.previewEmpty")}</p>
          )}
        </div>
      </div>

      {/* Footer Actions */}
      {showSaveButton && onSave && (
        <div className="flex items-center justify-between border-t border-[var(--glass-l2-border,var(--border))] px-3.5 py-2">
          <span className="text-[12px] text-[var(--muted-foreground)] tabular-nums">{value.length} chars · Ctrl+Enter</span>
          <Button size="sm" loading={saving} disabled={hasUploading || !value.trim()} onClick={onSave}>
            {saving ? t("common.saving") : saveLabel ?? t("common.save")}
          </Button>
        </div>
      )}

      {/* Mobile Keyboard-Docked Toolbar (<640px) */}
      <div
        data-testid="editor-mobile-toolbar"
        className={cn(
          "mokki-editor-kb-bar glass-nav glass-surface sm:hidden fixed inset-x-0 bottom-0 z-[var(--z-floating,30)] flex items-center gap-1 overflow-x-auto border-t border-[var(--border)] px-2 py-1.5",
          !editorFocused && kbOffset === 0 && "hidden",
        )}
      >
        {toolbarActions.map(({ icon: Icon, label, run }) => (
          <button
            key={label}
            type="button"
            aria-label={label}
            onPointerDown={(e) => e.preventDefault()}
            onClick={run}
            className="mokki-touch-target inline-flex shrink-0 items-center justify-center rounded-[var(--radius-xs)] text-[var(--foreground)]"
          >
            <Icon className="size-4" aria-hidden="true" />
          </button>
        ))}
        <button
          type="button"
          aria-label={t("attachments.upload")}
          onPointerDown={(e) => e.preventDefault()}
          onClick={() => fileInputRef.current?.click()}
          className="mokki-touch-target inline-flex shrink-0 items-center justify-center rounded-[var(--radius-xs)] text-[var(--foreground)]"
        >
          <ImagePlus className="size-4" aria-hidden="true" />
        </button>
        {onSave && (
          <Button size="sm" className="ml-auto shrink-0" disabled={hasUploading || !value.trim()} onClick={onSave}>
            {t("common.save")}
          </Button>
        )}
      </div>
    </div>
  );
}
