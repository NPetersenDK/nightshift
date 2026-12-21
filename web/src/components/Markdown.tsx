import React from "react";

function safeHref(url: string): string | null {
  const trimmed = url.trim();
  if (trimmed.startsWith("https://") || trimmed.startsWith("http://")) {
    return trimmed;
  }
  return null;
}

function renderInline(text: string, keyPrefix: string): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  const re = /(`[^`]+`|\*\*[^*]+\*\*|\*[^*]+\*|\[[^\]]+\]\([^)]+\))/g;
  let last = 0;
  let idx = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) {
      out.push(text.slice(last, m.index));
    }
    const tok = m[0];
    const k = `${keyPrefix}-${idx++}`;
    if (tok.startsWith("`") && tok.endsWith("`")) {
      out.push(<code key={k}>{tok.slice(1, -1)}</code>);
    } else if (tok.startsWith("**") && tok.endsWith("**")) {
      out.push(<strong key={k}>{tok.slice(2, -2)}</strong>);
    } else if (tok.startsWith("*") && tok.endsWith("*")) {
      out.push(<em key={k}>{tok.slice(1, -1)}</em>);
    } else if (tok.startsWith("[")) {
      const sep = tok.indexOf("](");
      const label = tok.slice(1, sep);
      const rawUrl = tok.slice(sep + 2, -1);
      const href = safeHref(rawUrl);
      if (href) {
        out.push(
          <a key={k} href={href} target="_blank" rel="noreferrer">
            {label}
          </a>
        );
      } else {
        out.push(tok);
      }
    }
    last = re.lastIndex;
  }
  if (last < text.length) {
    out.push(text.slice(last));
  }
  return out;
}

export function Markdown({
  text,
  empty = "Nothing added yet.",
  onToggleCheck,
}: {
  text: string;
  empty?: string;
  onToggleCheck?: (lineIndex: number, checked: boolean) => void;
}) {
  if (!text.trim()) {
    return <div className="wi-empty">{empty}</div>;
  }

  const lines = text.split("\n");
  const blocks: React.ReactNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block
    if (line.trim().startsWith("```")) {
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      i++; // skip closing fence
      blocks.push(
        <pre key={`code-${i}`} className="prompt-preview">
          {codeLines.join("\n")}
        </pre>
      );
      continue;
    }

    // Headings (capped at h3 per design language)
    if (line.startsWith("### ") || line.startsWith("## ") || line.startsWith("# ")) {
      const content = line.replace(/^#{1,3}\s+/, "");
      blocks.push(<h3 key={`h-${i}`}>{renderInline(content, `h-${i}`)}</h3>);
      i++;
      continue;
    }

    // Checklist or bullet list
    if (/^\s*[-*]\s+/.test(line)) {
      const items: React.ReactNode[] = [];
      while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
        const curLineIdx = i;
        const cur = lines[i].replace(/^\s*[-*]\s+/, "");
        const cbMatch = cur.match(/^\[( |x|X)\]\s*(.*)$/);
        if (cbMatch) {
          const checked = cbMatch[1].toLowerCase() === "x";
          items.push(
            <li key={`li-${curLineIdx}`} className="md-check">
              <label className="checkbox">
                <input
                  type="checkbox"
                  checked={checked}
                  disabled={!onToggleCheck}
                  onChange={() => onToggleCheck?.(curLineIdx, !checked)}
                />
                <span>{renderInline(cbMatch[2], `cb-${curLineIdx}`)}</span>
              </label>
            </li>
          );
        } else {
          items.push(<li key={`li-${curLineIdx}`}>{renderInline(cur, `li-${curLineIdx}`)}</li>);
        }
        i++;
      }
      blocks.push(
        <ul key={`ul-${i}`} className="md-list">
          {items}
        </ul>
      );
      continue;
    }

    if (line.trim() === "") {
      i++;
      continue;
    }

    blocks.push(
      <p key={`p-${i}`} className="md-p">
        {renderInline(line, `p-${i}`)}
      </p>
    );
    i++;
  }

  return <div className="md-body">{blocks}</div>;
}

export function toggleMarkdownCheckbox(text: string, lineIndex: number, checked: boolean): string {
  const lines = text.split("\n");
  if (lineIndex < 0 || lineIndex >= lines.length) return text;
  lines[lineIndex] = lines[lineIndex].replace(
    /^(\s*[-*]\s+)\[(?: |x|X)\]/,
    `$1[${checked ? "x" : " "}]`
  );
  return lines.join("\n");
}
