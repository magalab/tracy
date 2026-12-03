import { useState } from "react";
import Popover from "@douyinfe/semi-ui/lib/es/popover";
import { usePreferences } from "../i18n";
import type { User } from "../types";

type UserMenuProps = {
  user: User;
  collapsed?: boolean;
  onLogout: () => void;
};

export function UserMenu({ user, collapsed = false, onLogout }: UserMenuProps) {
  const { t } = usePreferences();
  const [open, setOpen] = useState(false);

  const content = (
    <div className="user-popover" role="menu">
      {collapsed && (
        <div className="user-popover-account">
          <strong>{user.name}</strong>
          <small>{user.email}</small>
        </div>
      )}
      <button
        className="user-popover-action"
        onClick={() => {
          setOpen(false);
          onLogout();
        }}
        role="menuitem"
        type="button"
      >
        {t("signOut")}
      </button>
    </div>
  );

  return (
    <div className="user-menu">
      <Popover
        content={content}
        position={collapsed ? "rightBottom" : "topLeft"}
        spacing={8}
        trigger="click"
        visible={open}
        onVisibleChange={setOpen}
      >
        <button
          className="user-summary"
          aria-expanded={open}
          aria-haspopup="menu"
          title={collapsed ? `${user.name} (${user.email})` : t("signedIn")}
          type="button"
        >
          <span className="user-avatar">{user.name.slice(0, 1).toUpperCase()}</span>
          <span>
            <b>{user.name}</b>
            <small>{user.email}</small>
          </span>
          <span className="user-menu-chevron" aria-hidden="true">
            {open ? "⌃" : "⌄"}
          </span>
        </button>
      </Popover>
    </div>
  );
}
