let quiet = false;

export function isQuietFocus(): boolean {
  return quiet;
}

export function focusQuietly(element: HTMLElement) {
  quiet = true;
  try {
    element.focus();
  } finally {
    quiet = false;
  }
}
