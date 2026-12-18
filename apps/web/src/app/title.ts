import { useEffect } from "preact/hooks";

export function useTitle(text: string) {
  useEffect(() => {
    document.title = text;
  }, [text]);
}
