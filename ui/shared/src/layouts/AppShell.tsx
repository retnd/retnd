/**
 * The frame every signed-in page renders inside: header, section nav, the
 * content column, and the terminal docked under all of it.
 *
 * The dock is here rather than on a page for a structural reason (issue
 * #599). React Router swaps what is inside <main>, so a panel in there
 * unmounts on every navigation and starts its buffer, its cursor and its
 * scroll position again. A sibling of the nav/main row never unmounts, so
 * all of that survives the whole session.
 *
 * It is fixed to the browser window (#617), so it no longer takes space
 * out of the row and the content column no longer shrinks around it.
 * <main> reserves the height the dock publishes instead. That padding is
 * load-bearing rather than cosmetic: without it the last row of a long
 * table sits behind the terminal permanently, which is the objection the
 * in-flow arrangement was built around and the reason this reserves
 * rather than simply letting the panel cover things.
 *
 * The shell is deliberately thin on decisions and carries only two, plus the
 * width of the side panel, which the reader drags and the browser remembers. The
 * titlebar strip appears for embedded providers alone, because drawing
 * host chrome on a platform that does not have any would be inventing an
 * affordance the operator's window manager will not honour. And the nav
 * counts arrive as props rather than being read from the graph here, so
 * this file stays renderable in a test with no graph behind it, which is
 * what several of the page suites rely on.
 *
 * Everything else is layout. If a change here needs a comment about what
 * it does, it probably belongs in a page instead.
 */
import { useState } from "react";
import type { CSSProperties, ReactNode } from "react";
import { NavLink } from "react-router-dom";
import { ActivityDock, DOCK_BAR_HEIGHT } from "@shared/components/ActivityDock";
import { Logo, Wordmark } from "@shared/components/Logo";
import { PlatformBadge } from "@shared/components/PlatformBadge";
import { StatusBadge } from "@shared/components/StatusBadge";
import { Icon } from "@shared/design-system/icons";
import type { IconName } from "@shared/design-system/icons";
import { usePlatform } from "@shared/platform/PlatformContext";
import { InfoTooltip } from "@shared/tooltips/InfoTooltip";
import type { TooltipId } from "@shared/tooltips/tooltips";
import type { SystemHealth, VersionInfo } from "@shared/types/operation";
import { formatBackupsCount } from "./navCounts";
import { NavResizeHandle } from "./NavResizeHandle";
import { SettingsTree } from "./SettingsTree";
import { readNavWidth, saveNavWidth } from "./navWidth";

export interface NavCounts {
  sets?: number;
  backups?: number;
  quarantine?: number;
}

/** The seven section rows. Every one of these was a geometric character
 *  until #621, and this nav is where that hurt most: the dashboard was a
 *  hollow diamond, and backup sets and backups were a square hatched
 *  horizontally and a square hatched vertically, which at 13px is one
 *  shape twice.
 *
 *  Repositories is EPIC K's (issue #788), and it is a section of its own
 *  rather than a card under Settings because a repository domain is
 *  operational: it has health, it has maintenance that falls due, and it
 *  is where an operator goes when a backup set is fine and the store
 *  under it is not. */
const NAV: {
  to: string;
  label: string;
  icon: IconName;
  end?: boolean;
  count?: keyof NavCounts;
  /** How this row's count reads, when a bare number would not do. A label
   *  here makes the badge an image with that spoken form. */
  formatCount?: (n: number) => { text: string; label?: string };
  alert?: boolean;
  /** What this section is, in the registry (issue #834). Named per row
   *  rather than derived from the route, so a renamed route is a compile
   *  error here instead of six silently unexplained nav rows. */
  tip: TooltipId;
}[] = [
  { to: "/", label: "Dashboard", icon: "dashboard", end: true, tip: "nav.dashboard" },
  { to: "/sets", label: "Backup sets", icon: "backup-sets", count: "sets", tip: "nav.sets" },
  { to: "/backups", label: "Backups", icon: "backups", count: "backups", formatCount: formatBackupsCount, tip: "nav.backups" },
  { to: "/activity", label: "Activity", icon: "activity", tip: "nav.activity" },
  {
    to: "/quarantine", label: "Quarantine", icon: "quarantine", count: "quarantine", alert: true,
    tip: "nav.quarantine"
  },
  { to: "/repositories", label: "Repositories", icon: "repositories", tip: "nav.repositories" },
  { to: "/settings", label: "Settings", icon: "settings", tip: "nav.settings" }
];

export function AppShell({
  health,
  version,
  counts,
  theme,
  onToggleTheme,
  onSignOut,
  children
}: {
  health: SystemHealth | null;
  version: VersionInfo | null;
  counts: NavCounts;
  theme: "light" | "dark";
  onToggleTheme(): void;
  onSignOut(): void;
  children: ReactNode;
}) {
  const { bridge } = usePlatform();
  const embedded = bridge.capabilities().embeddedWindow;
  const [navWidth, setNavWidth] = useState(readNavWidth);
  const resizeNav = (width: number) => {
    setNavWidth(width);
    saveNavWidth(width);
  };

  return (
    <div style={{ minHeight: "100vh", display: "flex", flexDirection: "column", background: "var(--bg)" }}>
      {/* Only embedded providers draw a titlebar. Everyone else gets nothing —
          we do not fake host chrome (§46). */}
      {embedded ? (
        <div
          style={{
            height: 30, flex: "none", display: "flex", alignItems: "center", gap: 8,
            padding: "0 12px", background: "var(--platform-titlebar, var(--surface-3))",
            borderBottom: "1px solid var(--border)", fontSize: "var(--text-sm)",
            color: "var(--text-2)", fontFamily: "var(--font-mono)"
          }}
        >
          {"retnd \u2014 " + bridge.name}
        </div>
      ) : null}

      <header className="shell-header">
        <div className="shell-header__brand">
          <Logo size={24} title="retnd" />
          <Wordmark size={14} />
        </div>

        {health ? (
          <InfoTooltip id="shell.service-status">
            <StatusBadge tone={health.serviceRunning ? "ok" : "danger"} icon={health.serviceRunning ? "status-active" : "failure"}>
              {(health.serviceRunning ? "Service running" : "Service stopped") +
                (version ? " \u00b7 v" + version.service : "")}
            </StatusBadge>
          </InfoTooltip>
        ) : null}

        <div style={{ flex: 1 }} />

        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
          <InfoTooltip id="shell.theme-toggle" alignEnd>
            <button className="btn btn--sm" onClick={onToggleTheme} aria-label="Toggle colour theme">
              {theme === "light" ? "Dark" : "Light"}
            </button>
          </InfoTooltip>
          <InfoTooltip id="shell.sign-out" alignEnd>
            <button className="btn btn--sm btn--quiet" onClick={onSignOut}>Sign out</button>
          </InfoTooltip>
        </div>
      </header>

      <div className="shell-body" style={{ "--nav-width": navWidth + "px" } as CSSProperties}>
        <div className="shell-side">
        <nav aria-label="Sections" className="shell-nav">
          {NAV.map((item) => {
            const count = item.count ? counts[item.count] : undefined;
            const shown = count && item.formatCount ? item.formatCount(count) : undefined;
            return (
              // One tooltip per row, covering the count inside it too: a
              // second host nested in this one would open two overlapping
              // pop-ups from a single hover, so what the number means is
              // said in the row's own copy instead.
              <InfoTooltip key={item.to} id={item.tip} block>
                <NavLink
                  to={item.to}
                  end={item.end}
                  style={({ isActive }) => ({
                    display: "flex", alignItems: "center", gap: 9, height: 33,
                    padding: "0 10px", borderRadius: 7, textDecoration: "none",
                    fontSize: 13.5,
                    background: isActive ? "var(--accent-quiet)" : "transparent",
                    color: isActive ? "var(--text)" : "var(--text-2)",
                    fontWeight: isActive ? 600 : 400
                  })}
                >
                  <span
                    aria-hidden="true"
                    style={{ width: 15, display: "inline-flex", justifyContent: "center", opacity: 0.7 }}
                  >
                    {/* Sized off the row rather than off the text, because
                        these are the six icons that have to be told apart
                        from each other rather than read alongside a word.
                        13px is where the two hatched squares they replace
                        became the same shape. */}
                    <Icon name={item.icon} size={14} />
                  </span>
                  <span style={{ flex: 1 }}>{item.label}</span>
                  {count ? (
                    <span
                      className="mono"
                      // A bare span cannot carry a name, so a badge with a
                      // spoken form is an image of its text with that form.
                      role={shown?.label ? "img" : undefined}
                      aria-label={shown?.label}
                      style={{
                        fontSize: "var(--text-xs)", padding: "1px 6px",
                        borderRadius: "var(--radius-pill)",
                        background: item.alert ? "var(--warn-quiet)" : undefined,
                        border: item.alert ? "1px solid var(--warn)" : undefined,
                        color: item.alert ? "var(--text)" : "var(--text-2)"
                      }}
                    >
                      {shown ? shown.text : count}
                    </span>
                  ) : null}
                </NavLink>
              </InfoTooltip>
            );
          })}

          <SettingsTree />

          <div className="shell-nav__spacer" />
          <div className="shell-nav__platform">
            <InfoTooltip id="shell.platform" block>
              <PlatformBadge compact />
            </InfoTooltip>
          </div>
        </nav>
        <NavResizeHandle width={navWidth} onChange={resizeNav} />
        </div>

        <main
          className="shell-main"
          style={{ paddingBottom: `var(--dock-height, ${DOCK_BAR_HEIGHT}px)` }}
        >
          <div className="shell-main__inner">
            {children}
          </div>
        </main>
      </div>

      <ActivityDock />
    </div>
  );
}
