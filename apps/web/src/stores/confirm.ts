import { type ReadonlySignal, signal } from "@preact/signals";

/** A question shown in the confirmation dialog, with the action to run if accepted. */
export type Ask = { title: string; detail: string; action: string; run: () => void };

const question = signal<Ask | null>(null);

export const asking: ReadonlySignal<Ask | null> = question;

export function ask(next: Ask) {
  question.value = next;
}

export function dismiss() {
  question.value = null;
}
