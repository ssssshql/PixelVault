import { useState, type ReactElement } from "react";
import { IconList, IconPhoto, IconSmartphone, IconUpload } from "./icons";
import type { Status } from "./bindings";

export type TabId = "sync" | "files" | "ledger" | "device";

interface Tab {
  id: TabId;
  label: string;
  icon: (p: { size?: number }) => ReactElement;
}

const TABS: Tab[] = [
  { id: "sync", label: "同步", icon: IconUpload },
  { id: "files", label: "文件", icon: IconPhoto },
  { id: "ledger", label: "账本", icon: IconList },
  { id: "device", label: "设备", icon: IconSmartphone },
];

interface Props {
  active: TabId;
  onChange: (id: TabId) => void;
  status: Status | null;
  signedIn: boolean;
  fileCount: number;
  ledgerCount: number;
}

/**
 * M3 primary navigation tabs.
 *
 * A tab bar keeps each screen to one job instead of stacking every panel on a
 * single page. Counts are shown as small badges so the user can see pending
 * work without switching tabs.
 */
export default function TabBar({ active, onChange, status, signedIn, fileCount, ledgerCount }: Props) {
  const badgeFor = (id: TabId): number | null => {
    if (id === "files") return fileCount || null;
    if (id === "ledger") return ledgerCount || null;
    return null;
  };

  return (
    <nav className="tabbar" role="tablist" aria-label="主导航">
      {TABS.map((t) => {
        const Icon = t.icon;
        const badge = badgeFor(t.id);
        const isActive = active === t.id;
        return (
          <button
            key={t.id}
            role="tab"
            aria-selected={isActive}
            className={`tab ${isActive ? "active" : ""}`}
            onClick={() => onChange(t.id)}
          >
            <Icon size={18} />
            <span>{t.label}</span>
            {badge !== null && <span className="tab-badge">{badge > 99 ? "99+" : badge}</span>}
            {t.id === "device" && signedIn && status && !status.bearerOK && (
              <span className="tab-dot warn" title="Bearer 失效，需重新登录" />
            )}
          </button>
        );
      })}
    </nav>
  );
}

export function useTabs(initial: TabId = "sync") {
  return useState<TabId>(initial);
}
