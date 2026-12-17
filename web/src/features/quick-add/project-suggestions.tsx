import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react";

import { nameKey, type Name, type Scanned } from "@/lib/typed/typed";
import { cn } from "@/ui/cn";

// A closing quote followed by whitespace ends a quoted name in typed entry.
function marker(name: string) {
  if (!/\p{White_Space}/u.test(name) && !/^["“”'‘’]/u.test(name)) return "/" + name;
  if (!/["“”]\p{White_Space}/u.test(name)) return `/"${name}"`;
  if (!/['‘’]\p{White_Space}/u.test(name)) return `/'${name}'`;
  return null;
}

export function projectSuggestions(
  scan: Scanned,
  caret: number | null,
  projects: readonly Name[] | null,
) {
  if (caret === null || !projects) return null;
  const word = scan.words.find((w) => w.end === caret);
  if (!word || !word.text.startsWith("/") || word.named || scan.kept.includes(word.text))
    return null;
  const prefix = nameKey(word.text.slice(1).replace(/^["“”'‘’]/u, ""));
  if (!prefix) return null;

  // Slash syntax resolves by name alone. Leave ambiguous names to More.
  const matches = new Map<string, Name | null>();
  for (const project of projects) {
    const key = nameKey(project.name);
    if (key.startsWith(prefix)) matches.set(key, matches.has(key) ? null : project);
  }
  const options = [];
  for (const project of matches.values()) {
    if (!project) continue;
    const token = marker(project.name);
    if (token && !scan.kept.includes(token)) options.push({ ...project, token });
  }
  if (!options.length) return null;
  return {
    options,
    before: scan.points.slice(0, word.start).join(""),
    after: scan.points.slice(caret).join(""),
  };
}

export function useProjectMenu(
  suggestions: ReturnType<typeof projectSuggestions>,
  input: RefObject<HTMLInputElement | null>,
  change: (value: string) => void,
  dismiss: () => void,
  inline: boolean,
) {
  const id = useId();
  const [index, setIndex] = useState(0);
  const active = suggestions && index < suggestions.options.length ? index : 0;
  const activeId = suggestions?.options[active].id;
  const selected = useRef<HTMLButtonElement>(null);
  const caret = useRef<number | null>(null);
  useLayoutEffect(() => {
    if (caret.current !== null) {
      input.current?.setSelectionRange(caret.current, caret.current);
      caret.current = null;
    }
  });
  useLayoutEffect(() => {
    selected.current?.scrollIntoView?.({ block: "nearest" });
  }, [active, activeId]);

  function accept(token: string) {
    if (!suggestions) return;
    const { before, after } = suggestions;
    const start = before + token;
    caret.current = start.length + 1;
    change(start + (after || " "));
  }

  function handleKey(e: KeyboardEvent<HTMLInputElement>) {
    if (
      !suggestions ||
      (e.key !== "Enter" && (e.shiftKey || e.metaKey || e.ctrlKey || e.altKey)) ||
      e.nativeEvent.isComposing ||
      e.keyCode === 229
    )
      return false;
    const { options } = suggestions;
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp":
        setIndex((active + (e.key === "ArrowDown" ? 1 : -1) + options.length) % options.length);
        break;
      case "Enter":
      case "Tab":
        if (!e.repeat) accept(options[active].token);
        break;
      case "Escape":
        dismiss();
        break;
      default:
        return false;
    }
    e.preventDefault();
    e.stopPropagation();
    return true;
  }

  return {
    reset: () => setIndex(0),
    handleKey,
    attributes: suggestions
      ? {
          "aria-autocomplete": "list" as const,
          "aria-controls": id,
          "aria-activedescendant": id + "-" + active,
        }
      : {},
    menu: suggestions && (
      <div
        role="listbox"
        aria-label="Projects"
        id={id}
        // Closing on blur must not move More or Add between pointer down and click.
        className="absolute left-0 top-full z-20 mt-1 max-h-52 w-full max-w-sm overflow-y-auto rounded-xl border border-line bg-raised p-1 text-sm shadow-lg"
      >
        {suggestions.options.map(({ id: projectId, name, token }, i) => (
          <button
            type="button"
            tabIndex={-1}
            key={projectId}
            id={id + "-" + i}
            role="option"
            aria-selected={i === active}
            ref={i === active ? selected : null}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => accept(token)}
            className={cn(
              "flex w-full text-left cursor-pointer items-center gap-2 rounded-lg px-3 py-2 hover:bg-chip",
              !inline && "min-h-11",
              i === active && "bg-chip font-medium outline-1 outline-focus",
            )}
          >
            <span aria-hidden="true" className="text-muted">
              /
            </span>
            <bdi className="min-w-0 break-words">{name}</bdi>
            {inline && i === active && (
              <span aria-hidden="true" className="ml-auto text-xs text-muted">
                Tab
              </span>
            )}
          </button>
        ))}
      </div>
    ),
  };
}
