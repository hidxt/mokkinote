import { computeMindmapLayout } from "./layout";
import type { MindmapDocument, MindmapLayoutMode, MindmapNode } from "./types";

function escapeXml(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&apos;");
}

function sanitizeFilename(name: string): string {
  return (name || "mokkinote-mindmap").replace(/[\\/:*?"<>|]/g, "_").slice(0, 80);
}

/**
 * Exports a MindmapNode tree to a clean, indented Markdown hierarchical outline.
 */
export function exportMindmapToMarkdown(root: MindmapNode, title?: string): string {
  const lines: string[] = [];
  lines.push(`# ${title?.trim() || root.text || "Mindmap"}`);
  if (root.note?.trim()) {
    lines.push("", `> ${root.note.trim().replace(/\n/g, "\n> ")}`);
  }
  lines.push("");

  const walk = (node: MindmapNode, depth: number) => {
    const indent = "  ".repeat(depth);
    lines.push(`${indent}- ${node.text}`);
    if (node.note?.trim()) {
      lines.push(`${indent}  > ${node.note.trim().replace(/\n/g, " ")}`);
    }
    for (const child of node.children) {
      walk(child, depth + 1);
    }
  };

  for (const child of root.children) {
    walk(child, 0);
  }

  return `${lines.join("\n").trimEnd()}\n`;
}

/**
 * Exports a MindmapDocument to canonical Schema v1 JSON.
 */
export function exportMindmapToJson(doc: Pick<MindmapDocument, "id" | "title" | "schemaVersion" | "layout" | "revision" | "tree">): string {
  return `${JSON.stringify(
    {
      id: doc.id,
      title: doc.title,
      schemaVersion: 1,
      layout: doc.layout,
      revision: doc.revision,
      tree: doc.tree,
    },
    null,
    2,
  )}\n`;
}

/**
 * Exports the computed d3-flextree hierarchical layout as a self-contained, XSS-safe SVG string.
 */
export function exportMindmapToSvg(root: MindmapNode, layout: MindmapLayoutMode, title?: string): string {
  const computed = computeMindmapLayout(root, layout);
  const { minX, minY, width, height } = computed.bounds;

  const edgeSvg = computed.edges
    .map(
      (e) =>
        `<path d="${escapeXml(e.pathD)}" fill="none" stroke="#8C9991" stroke-width="1.8" stroke-linecap="round" />`,
    )
    .join("\n    ");

  const nodeSvg = computed.nodes
    .map((n) => {
      const x = (n.x - n.width / 2).toFixed(1);
      const y = (n.y - n.height / 2).toFixed(1);
      const isRoot = n.depth === 0;
      const fill = n.node.style?.fill || (isRoot ? "#EBF2EE" : "#FFFFFF");
      const stroke = n.node.style?.stroke || (isRoot ? "#5F745B" : "#D6DDD8");
      const textColor = n.node.style?.textColor || "#1F2622";
      const rx = isRoot ? 14 : n.node.style?.shape === "pill" ? 999 : 10;
      const fontSize = isRoot ? 15 : 13;
      const fontWeight = isRoot ? 600 : 500;
      const label = n.node.text.length > 34 ? `${n.node.text.slice(0, 33)}…` : n.node.text;

      return [
        `<g>`,
        `  <rect x="${x}" y="${y}" width="${n.width}" height="${n.height}" rx="${rx}" fill="${escapeXml(fill)}" stroke="${escapeXml(stroke)}" stroke-width="${isRoot ? 2 : 1.25}" />`,
        `  <text x="${n.x.toFixed(1)}" y="${(n.y + 4.5).toFixed(1)}" text-anchor="middle" font-family="system-ui, -apple-system, sans-serif" font-size="${fontSize}" font-weight="${fontWeight}" fill="${escapeXml(textColor)}">${escapeXml(label)}</text>`,
        `</g>`,
      ].join("\n    ");
    })
    .join("\n    ");

  return [
    `<?xml version="1.0" encoding="UTF-8"?>`,
    `<svg xmlns="http://www.w3.org/2000/svg" width="${Math.ceil(width)}" height="${Math.ceil(height)}" viewBox="${minX.toFixed(1)} ${minY.toFixed(1)} ${width.toFixed(1)} ${height.toFixed(1)}">`,
    `  <title>${escapeXml(title || root.text || "MokkiNote Mindmap")}</title>`,
    `  <rect x="${minX.toFixed(1)}" y="${minY.toFixed(1)}" width="${width.toFixed(1)}" height="${height.toFixed(1)}" fill="#F9FAF8" />`,
    `  <g id="edges">`,
    `    ${edgeSvg}`,
    `  </g>`,
    `  <g id="nodes">`,
    `    ${nodeSvg}`,
    `  </g>`,
    `</svg>`,
  ].join("\n");
}

/**
 * Renders the self-contained SVG to a 2x HiDPI Canvas and triggers PNG download.
 */
export async function exportMindmapToPng(
  root: MindmapNode,
  layout: MindmapLayoutMode,
  title?: string,
): Promise<void> {
  const svgString = exportMindmapToSvg(root, layout, title);
  const computed = computeMindmapLayout(root, layout);
  const scale = 2;
  const width = Math.max(1, Math.ceil(computed.bounds.width));
  const height = Math.max(1, Math.ceil(computed.bounds.height));

  const svgBlob = new Blob([svgString], { type: "image/svg+xml;charset=utf-8" });
  const svgUrl = URL.createObjectURL(svgBlob);

  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error("Failed to render mindmap SVG into PNG"));
      el.src = svgUrl;
    });

    const canvas = document.createElement("canvas");
    canvas.width = width * scale;
    canvas.height = height * scale;
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("Canvas 2D context unavailable");
    ctx.scale(scale, scale);
    ctx.fillStyle = "#F9FAF8";
    ctx.fillRect(0, 0, width, height);
    ctx.drawImage(img, 0, 0, width, height);

    const pngBlob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, "image/png"));
    if (!pngBlob) throw new Error("PNG export failed");

    const pngUrl = URL.createObjectURL(pngBlob);
    const a = document.createElement("a");
    a.href = pngUrl;
    a.download = `${sanitizeFilename(title || root.text)}.png`;
    a.click();
    URL.revokeObjectURL(pngUrl);
  } finally {
    URL.revokeObjectURL(svgUrl);
  }
}

/**
 * Reserved extension stub for future .xmind (ZIP + content.json) packaging.
 */
export function exportMindmapToXmindPlaceholder(): { supported: false; format: "xmind"; plannedSchema: "xmind-zen-json" } {
  return {
    supported: false,
    format: "xmind",
    plannedSchema: "xmind-zen-json",
  };
}

export function triggerFileDownload(filename: string, content: string, mimeType: string): void {
  const blob = new Blob([content], { type: mimeType });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = sanitizeFilename(filename);
  a.click();
  URL.revokeObjectURL(url);
}
