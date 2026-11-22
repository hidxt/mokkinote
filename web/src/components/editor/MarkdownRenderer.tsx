import "katex/dist/katex.min.css";
import { Check, Copy } from "lucide-react";
import { isValidElement, type ReactElement, type ReactNode, useEffect, useId, useMemo, useState } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import rehypeHighlight from "rehype-highlight";
import rehypeKatex from "rehype-katex";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { cn } from "@/lib/cn";
import { useThemeStore } from "@/stores/themeStore";

export interface MarkdownHeading {
  level: number;
  text: string;
  id: string;
}

export function slugifyHeading(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .replace(/\s+/g, "-")
    .replace(/-+/g, "-") || "section";
}

export function extractHeadings(markdown: string): MarkdownHeading[] {
  const headings: MarkdownHeading[] = [];
  let inFence = false;
  for (const rawLine of markdown.split("\n")) {
    const line = rawLine.trim();
    if (/^(`{3,}|~{3,})/.test(line)) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    const match = /^(#{1,6})\s+(.+?)\s*#*$/.exec(line);
    if (match) {
      const level = match[1]!.length;
      const text = match[2]!.trim();
      headings.push({ level, text, id: slugifyHeading(text) });
    }
  }
  return headings;
}

/**
 * Strict XSS sanitization schema:
 * - No script, style, iframe, object, embed, form, or inline style attributes
 * - Only safe protocols (http, https, mailto) — strips javascript:, vbscript:, data:text/html
 */
export const MOKKI_SANITIZE_SCHEMA = {
  ...defaultSchema,
  tagNames: (defaultSchema.tagNames ?? []).filter(
    (tag) => !["script", "style", "iframe", "object", "embed", "form", "textarea", "select", "button"].includes(tag),
  ),
  attributes: {
    ...defaultSchema.attributes,
    "*": (defaultSchema.attributes?.["*"] ?? []).filter((attr) => attr !== "style" && !(typeof attr === "string" && attr.startsWith("on"))),
    code: [["className", /^language-[\w-]+$/, /^hljs.*$/]],
    span: [["className", /^hljs-[\w-]+$/, /^katex.*$/, /^mord|mbin|mrel|mopen|mclose|mpunct|minner|mop|strut|base|vlist.*$/]],
    div: [["className", /^katex.*$/, /^math.*$/]],
    input: [
      ["type", "checkbox"],
      ["disabled", true],
      ["checked", true],
    ],
    a: ["href", "title", "target", "rel"],
    img: ["src", "alt", "title", "width", "height", "loading"],
  },
  protocols: {
    href: ["http", "https", "mailto"],
    src: ["http", "https", "blob"],
  },
};

function extractText(node: ReactNode): string {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(extractText).join("");
  if (isValidElement(node)) {
    const props = node.props as { children?: ReactNode };
    return extractText(props.children);
  }
  return "";
}

function MermaidBlock({ chart }: { chart: string }) {
  const uniqueId = useId().replace(/:/g, "");
  const resolvedAppearance = useThemeStore((s) => s.resolvedAppearance);
  const palette = useThemeStore((s) => s.palette);
  const isDark = resolvedAppearance === "dark" || palette === "midnight";
  const [svgMarkup, setSvgMarkup] = useState<string>("");
  const [error, setError] = useState<string>("");

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const mermaidModule = await import("mermaid");
        const mermaid = mermaidModule.default;
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: "strict",
          htmlLabels: false,
          theme: isDark ? "dark" : "neutral",
        });
        const rendered = await mermaid.render(`mokki-mmd-${uniqueId}`, chart);
        if (active) {
          setSvgMarkup(rendered.svg);
          setError("");
        }
      } catch (err) {
        if (active) {
          setError(err instanceof Error ? err.message : "Mermaid diagram syntax error");
          setSvgMarkup("");
        }
      }
    })();
    return () => {
      active = false;
    };
  }, [chart, isDark, uniqueId]);

  if (error) {
    return (
      <div className="mokki-mermaid rounded-[var(--radius-sm)] border border-[var(--destructive)]/40 p-3 text-[12px] text-[var(--destructive)]">
        Mermaid: {error}
      </div>
    );
  }

  if (!svgMarkup) {
    return <div className="mokki-mermaid p-3 text-[12px] text-[var(--muted-foreground)]">Rendering diagram…</div>;
  }

  return <div className="mokki-mermaid overflow-x-auto" dangerouslySetInnerHTML={{ __html: svgMarkup }} />;
}

function CodeBlockPre({ children }: { children?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const resolvedAppearance = useThemeStore((s) => s.resolvedAppearance);
  const palette = useThemeStore((s) => s.palette);
  const isDark = resolvedAppearance === "dark" || palette === "midnight";

  const codeEl = isValidElement(children) ? (children as ReactElement<{ className?: string; children?: ReactNode }>) : null;
  const className = codeEl?.props.className ?? "";
  const langMatch = /language-([\w-]+)/.exec(className);
  const language = langMatch?.[1] ?? "text";
  const rawCode = extractText(codeEl?.props.children ?? children).replace(/\n$/, "");

  if (language === "mermaid") {
    return <MermaidBlock chart={rawCode} />;
  }

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(rawCode);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // Ignore clipboard failures
    }
  };

  return (
    <div className="mokki-code-block relative my-3 overflow-hidden rounded-[var(--radius-sm)] border border-[var(--border)]" data-code-theme={isDark ? "dark" : "light"}>
      <div className="flex items-center justify-between border-b border-[var(--border)] bg-[var(--muted)]/60 px-3 py-1 text-[11px] font-mono text-[var(--muted-foreground)]">
        <span>{language}</span>
        <button
          type="button"
          onClick={() => void handleCopy()}
          aria-label="Copy code"
          className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 hover:bg-[var(--accent)] hover:text-[var(--foreground)] cursor-pointer"
        >
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
          <span>{copied ? "Copied" : "Copy"}</span>
        </button>
      </div>
      <pre className="m-0 overflow-x-auto p-3 text-[13px] leading-relaxed">{children}</pre>
    </div>
  );
}

export interface MarkdownRendererProps {
  content: string;
  className?: string;
  onTaskToggle?: (taskIndex: number, nextChecked: boolean) => void;
}

export function MarkdownRenderer({ content, className, onTaskToggle }: MarkdownRendererProps) {
  const components = useMemo<Components>(() => {
    let taskCounter = 0;
    return {
      h1: ({ children }) => <h1 id={slugifyHeading(extractText(children))}>{children}</h1>,
      h2: ({ children }) => <h2 id={slugifyHeading(extractText(children))}>{children}</h2>,
      h3: ({ children }) => <h3 id={slugifyHeading(extractText(children))}>{children}</h3>,
      h4: ({ children }) => <h4 id={slugifyHeading(extractText(children))}>{children}</h4>,
      h5: ({ children }) => <h5 id={slugifyHeading(extractText(children))}>{children}</h5>,
      h6: ({ children }) => <h6 id={slugifyHeading(extractText(children))}>{children}</h6>,
      pre: ({ children }) => <CodeBlockPre>{children}</CodeBlockPre>,
      table: ({ children }) => (
        <div className="mokki-table-wrap overflow-x-auto my-3">
          <table>{children}</table>
        </div>
      ),
      a: ({ href, children, ...rest }) => {
        const safeHref = href && /^(https?:|mailto:|\/|#)/i.test(href) ? href : undefined;
        return (
          <a href={safeHref} target={safeHref?.startsWith("http") ? "_blank" : undefined} rel="noopener noreferrer" {...rest}>
            {children}
          </a>
        );
      },
      input: ({ type, checked, ...rest }) => {
        if (type === "checkbox") {
          const idx = taskCounter++;
          return (
            <input
              type="checkbox"
              checked={Boolean(checked)}
              disabled={!onTaskToggle}
              onChange={(e) => onTaskToggle?.(idx, e.target.checked)}
              className="mt-1 size-4 accent-[var(--primary)] cursor-pointer"
            />
          );
        }
        return <input type={type} {...rest} />;
      },
    };
  }, [onTaskToggle]);

  return (
    <div className={cn("mokki-prose", className)}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkMath]}
        rehypePlugins={[[rehypeSanitize, MOKKI_SANITIZE_SCHEMA], rehypeKatex, [rehypeHighlight, { detect: true, ignoreMissing: true }]]}
        components={components}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
}
