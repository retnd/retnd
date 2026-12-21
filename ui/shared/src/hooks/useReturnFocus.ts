import { useEffect, useState } from "react";
import { focusQuietly } from "@shared/tooltips/focusQuietly";

function focusedNow(): HTMLElement | null {
  return document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
}

export function useReturnFocus(open = true) {
  const [opener, setOpener] = useState<HTMLElement | null>(() => (open ? focusedNow() : null));
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) setOpener(focusedNow());
  }

  useEffect(() => {
    if (!open) return;
    return () => {
      if (opener?.isConnected && (document.activeElement === null || document.activeElement === document.body)) focusQuietly(opener);
    };
  }, [open, opener]);
}
