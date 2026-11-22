import { ChevronDown, ChevronRight, EyeOff, Hash } from "lucide-react";
import { useMemo, useState } from "react";
import type { TagItem } from "@/api/notes";
import { cn } from "@/lib/cn";

interface TreeNode {
  segment: string;
  fullPath: string;
  count: number;
  blurContent?: boolean;
  backgroundColor?: string | null;
  children: TreeNode[];
}

function buildTagTree(tags: TagItem[]): TreeNode[] {
  const rootMap = new Map<string, TreeNode>();

  for (const tag of tags) {
    const parts = tag.name.split("/").filter(Boolean);
    let currentMap = rootMap;
    let pathSoFar = "";

    parts.forEach((segment, idx) => {
      pathSoFar = pathSoFar ? `${pathSoFar}/${segment}` : segment;
      let node = currentMap.get(segment);
      if (!node) {
        node = {
          segment,
          fullPath: pathSoFar,
          count: 0,
          children: [],
        };
        currentMap.set(segment, node);
      }
      if (idx === parts.length - 1) {
        node.count = tag.noteCount;
        node.blurContent = tag.blurContent;
        node.backgroundColor = tag.backgroundColor;
      }
      const childMap = new Map(node.children.map((c) => [c.segment, c]));
      if (idx < parts.length - 1) {
        // Attach back via closure after recursion step
        const nextSeg = parts[idx + 1]!;
        let nextNode = childMap.get(nextSeg);
        if (!nextNode) {
          nextNode = { segment: nextSeg, fullPath: `${pathSoFar}/${nextSeg}`, count: 0, children: [] };
          node.children.push(nextNode);
          childMap.set(nextSeg, nextNode);
        }
        currentMap = childMap;
      }
    });
  }

  const sortNodes = (nodes: TreeNode[]): TreeNode[] =>
    nodes
      .sort((a, b) => a.segment.localeCompare(b.segment))
      .map((n) => ({ ...n, children: sortNodes(n.children) }));

  return sortNodes(Array.from(rootMap.values()));
}

export interface TagTreeProps {
  tags: TagItem[];
  selectedTag?: string;
  onSelectTag: (tag: string | undefined) => void;
}

export function TagTree({ tags, selectedTag, onSelectTag }: TagTreeProps) {
  const tree = useMemo(() => buildTagTree(tags), [tags]);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});

  const renderNode = (node: TreeNode, depth: number) => {
    const hasChildren = node.children.length > 0;
    const isOpen = expanded[node.fullPath] ?? true;
    const isSelected = selectedTag === node.fullPath;

    return (
      <div key={node.fullPath}>
        <div
          className={cn(
            "flex items-center gap-1 rounded-[var(--radius-xs)] px-2 py-1 text-[13px] transition-colors",
            isSelected
              ? "bg-[var(--accent)] text-[var(--accent-foreground)] font-medium"
              : "text-[var(--foreground)] hover:bg-[var(--accent)]/60",
          )}
          style={{ paddingLeft: `${depth * 14 + 6}px` }}
        >
          {hasChildren ? (
            <button
              type="button"
              aria-label={isOpen ? "Collapse tag" : "Expand tag"}
              onClick={() => setExpanded((prev) => ({ ...prev, [node.fullPath]: !isOpen }))}
              className="inline-flex size-4 shrink-0 items-center justify-center text-[var(--muted-foreground)] cursor-pointer"
            >
              {isOpen ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
            </button>
          ) : (
            <span className="inline-block w-4 shrink-0" />
          )}

          <button
            type="button"
            onClick={() => onSelectTag(isSelected ? undefined : node.fullPath)}
            className="flex min-w-0 flex-1 items-center gap-1.5 text-left cursor-pointer"
          >
            <Hash className="size-3.5 shrink-0 text-[var(--muted-foreground)]" aria-hidden="true" />
            <span className="truncate">{node.segment}</span>
            {node.blurContent && <EyeOff className="size-3 shrink-0 text-[var(--muted-foreground)]" aria-hidden="true" />}
          </button>

          {node.count > 0 && (
            <span className="shrink-0 text-[11px] text-[var(--muted-foreground)] tabular-nums">{node.count}</span>
          )}
        </div>

        {hasChildren && isOpen && node.children.map((child) => renderNode(child, depth + 1))}
      </div>
    );
  };

  if (tree.length === 0) {
    return null;
  }

  return <div className="space-y-0.5">{tree.map((node) => renderNode(node, 0))}</div>;
}
