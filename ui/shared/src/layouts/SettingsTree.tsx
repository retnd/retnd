import { useCallback, useEffect, useRef, useState } from "react";
import type { KeyboardEvent, MouseEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { sectionForHash } from "@shared/pages/settingsSections";

interface Panel {
  id: string;
  label: string;
  level: number;
}

const USER_SCROLL_KEYS = new Set(["PageUp", "PageDown", "Home", "End", "ArrowUp", "ArrowDown", " "]);
const SPY_LINE = 48;
const CLICK_LOCK_MS = 900;

function labelOf(el: Element): string {
  const heading = el.querySelector("[data-settings-label], h1, h2, h3, h4");
  if (heading) {
    const copy = heading.cloneNode(true) as Element;
    copy.querySelectorAll("button, [role=button], svg, [aria-hidden=true]").forEach((n) => n.remove());
    const text = (copy.textContent ?? "").replace(/\s+/g, " ").trim();
    if (text) return text;
  }
  const words = el.id.replace(/-/g, " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function readPanels(): Panel[] {
  return Array.from(document.querySelectorAll("[data-settings-section]"))
    .filter((el) => el.id)
    .map((el) => {
      let level = 1;
      for (let p = el.parentElement?.closest("[data-settings-section]"); p; p = p.parentElement?.closest("[data-settings-section]")) level++;
      return { id: el.id, label: labelOf(el), level };
    });
}

function usePanels(): Panel[] {
  const [panels, setPanels] = useState<Panel[]>(readPanels);
  useEffect(() => {
    let frame = 0;
    const refresh = () => {
      frame = 0;
      const next = readPanels();
      setPanels((prev) => (JSON.stringify(prev) === JSON.stringify(next) ? prev : next));
    };
    refresh();
    const observer = new MutationObserver(() => {
      if (!frame) frame = window.requestAnimationFrame(refresh);
    });
    observer.observe(document.querySelector("main") ?? document.body, { childList: true, subtree: true, characterData: true });
    return () => {
      observer.disconnect();
      if (frame) window.cancelAnimationFrame(frame);
    };
  }, []);
  return panels;
}

function panelClosestToLine(ids: string[]): string | null {
  let best: { id: string; top: number } | null = null;
  let above: { id: string; top: number } | null = null;
  for (const id of ids) {
    const el = document.getElementById(id);
    if (!el) continue;
    const top = el.getBoundingClientRect().top;
    if (top <= SPY_LINE && (!above || top > above.top)) above = { id, top };
    if (!best || top < best.top) best = { id, top };
  }
  return (above ?? best)?.id ?? null;
}

export function SettingsTree() {
  const { pathname, search, hash } = useLocation();
  const navigate = useNavigate();
  const onSettings = pathname === "/settings";
  const panels = usePanels();
  const [spied, setSpied] = useState<string | null>(null);
  const [pin, setPin] = useState<{ hash: string; id: string | null } | null>(null);
  const pinned = pin && pin.hash === hash ? pin.id : sectionForHash(hash);
  const [focused, setFocused] = useState<string | null>(null);
  const lockedUntil = useRef(0);
  const itemRefs = useRef(new Map<string, HTMLAnchorElement>());
  const idsKey = panels.map((p) => p.id).join(",");

  useEffect(() => {
    if (!onSettings || !idsKey) return;
    const ids = idsKey.split(",");
    let frame = window.requestAnimationFrame(() => {
      frame = 0;
      setSpied((prev) => prev ?? panelClosestToLine(ids));
    });
    const onScroll = () => {
      if (frame) return;
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        if (Date.now() < lockedUntil.current) return;
        const id = panelClosestToLine(ids);
        setSpied(id);
        if (!pinned && id && window.location.hash !== "#" + id) {
          window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search + "#" + id);
        }
      });
    };
    const unpin = () => setPin({ hash, id: null });
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (USER_SCROLL_KEYS.has(e.key) && !(e.target as Element | null)?.closest?.("[role=tree], [role=separator], input, textarea, select")) unpin();
    };
    const onPointer = (e: PointerEvent) => {
      if (e.target === document.documentElement) unpin();
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    window.addEventListener("wheel", unpin, { passive: true });
    window.addEventListener("touchmove", unpin, { passive: true });
    window.addEventListener("keydown", onKey);
    window.addEventListener("pointerdown", onPointer);
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
      window.removeEventListener("wheel", unpin);
      window.removeEventListener("touchmove", unpin);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("pointerdown", onPointer);
    };
  }, [onSettings, idsKey, hash, pinned]);

  const jump = useCallback(
    (id: string) => {
      lockedUntil.current = Date.now() + CLICK_LOCK_MS;
      setPin({ hash: "#" + id, id });
      setSpied(id);
      navigate({ pathname, search, hash: "#" + id });
      window.requestAnimationFrame(() => {
        const el = document.getElementById(id);
        if (!el) return;
        if (!el.hasAttribute("tabindex")) el.setAttribute("tabindex", "-1");
        el.scrollIntoView({ block: "start" });
        el.focus({ preventScroll: true });
      });
    },
    [navigate, pathname, search]
  );

  if (!onSettings || panels.length === 0) return null;

  const current = pinned && panels.some((p) => p.id === pinned) ? pinned : spied ?? panels[0].id;
  const tabStop = focused && panels.some((p) => p.id === focused) ? focused : current;

  const move = (from: string, to: string | undefined) => {
    if (to) itemRefs.current.get(to)?.focus();
    else itemRefs.current.get(from)?.focus();
  };

  const onKeyDown = (e: KeyboardEvent<HTMLAnchorElement>, index: number) => {
    const id = panels[index].id;
    if (e.key === "ArrowDown") move(id, panels[index + 1]?.id);
    else if (e.key === "ArrowUp") move(id, panels[index - 1]?.id);
    else if (e.key === "Home") move(id, panels[0].id);
    else if (e.key === "End") move(id, panels[panels.length - 1].id);
    else if (e.key === " ") jump(id);
    else return;
    e.preventDefault();
  };

  return (
    <ul role="tree" aria-label="Settings panels" className="settings-tree">
      {panels.map((panel, index) => (
        <li key={panel.id} role="none">
          <a
            ref={(el) => {
              if (el) itemRefs.current.set(panel.id, el);
              else itemRefs.current.delete(panel.id);
            }}
            role="treeitem"
            href={"#" + panel.id}
            title={panel.label}
            aria-level={panel.level}
            aria-selected={panel.id === current}
            aria-current={panel.id === current ? "location" : undefined}
            tabIndex={panel.id === tabStop ? 0 : -1}
            className="settings-tree__item"
            style={{ paddingLeft: 8 + (panel.level - 1) * 12 }}
            onFocus={() => setFocused(panel.id)}
            onKeyDown={(e) => onKeyDown(e, index)}
            onClick={(e: MouseEvent) => {
              e.preventDefault();
              jump(panel.id);
            }}
          >
            <span data-tree-label="" className="settings-tree__label">{panel.label}</span>
          </a>
        </li>
      ))}
    </ul>
  );
}
