import { asking, dismiss } from "../stores/confirm.ts";
import { ConfirmDialog } from "../ui/dialog.tsx";

export function Confirmation() {
  const question = asking.value;
  return question ? (
    <ConfirmDialog
      action={question.action}
      detail={question.detail}
      key={question}
      onClose={dismiss}
      onConfirm={question.run}
      title={question.title}
    />
  ) : null;
}
