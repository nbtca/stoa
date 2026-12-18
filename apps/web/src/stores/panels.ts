import { type ReadonlySignal, signal } from "@preact/signals";

const chat = signal(false);
const people = signal(false);
const devices = signal(false);
const shareMenu = signal(false);
const unreadCount = signal(0);
const toastText = signal<string | null>(null);
const pinnedKey = signal<string | null>(null);
let toastTimer: ReturnType<typeof setTimeout> | undefined;

export const chatOpen: ReadonlySignal<boolean> = chat;
export const peopleOpen: ReadonlySignal<boolean> = people;
export const devicesOpen: ReadonlySignal<boolean> = devices;
export const shareMenuOpen: ReadonlySignal<boolean> = shareMenu;
/** Chat messages from others that arrived while the chat was closed. */
export const unread: ReadonlySignal<number> = unreadCount;
/** A short confirmation, such as a copied link, cleared after a few seconds. */
export const toast: ReadonlySignal<string | null> = toastText;
/** The tile shown large, by key, or null to follow screen shares. Only this viewer sees it. */
export const pinned: ReadonlySignal<string | null> = pinnedKey;

/** Chat and the participant list share the side of the screen, so opening one closes the other. */
export function toggleChat() {
  chat.value = !chat.value;
  if (chat.value) {
    unreadCount.value = 0;
    people.value = false;
  }
}

export function togglePeople() {
  people.value = !people.value;
  if (people.value) {
    chat.value = false;
  }
}

export function setDevicesOpen(open: boolean) {
  devices.value = open;
}

export function setShareMenuOpen(open: boolean) {
  shareMenu.value = open;
}

export function togglePin(key: string) {
  pinnedKey.value = pinnedKey.value === key ? null : key;
}

export function countUnread() {
  if (!chat.value) {
    unreadCount.value++;
  }
}

export function showToast(text: string) {
  toastText.value = text;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toastText.value = null;
  }, 2500);
}

/** Closes every panel and clears the unread count, for leaving or joining a meeting. */
export function resetPanels() {
  chat.value = false;
  people.value = false;
  devices.value = false;
  shareMenu.value = false;
  unreadCount.value = 0;
}
