import { useLayoutEffect, useRef } from "react";
import { heightOf, keepHeight } from "./settings-heights";

/**
 * Keeps an element as tall while it loads as it was the last time it was
 * loaded, or `usual` if it never was, so that less moves once it is.
 */
export function useReservedHeight<T extends HTMLElement>(
  part: string,
  state: "loading" | "loaded" | "failed",
  usual = 0,
) {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    if (state === "loading") {
      const height = heightOf(part, element.offsetWidth) ?? usual;
      if (!height) return;
      // What is there already stays at the top of it.
      element.style.alignContent = "start";
      element.style.minHeight = `${height}px`;
      element.dataset.reserved = "";
      return;
    }
    // Not before what is inside has room of its own, whose effects come first:
    // shorter for a moment, the content would move the viewport at its end.
    element.style.alignContent = element.style.minHeight = "";
    delete element.dataset.reserved;
    if (state === "failed") return;
    const observer = new ResizeObserver(() =>
      keepHeight(part, element.offsetWidth, element.offsetHeight),
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [part, state, usual]);
  return ref;
}

/** What a part is in, from what it was answered and what went wrong. */
export const loadState = (known: boolean, error: unknown) =>
  known ? "loaded" : error ? "failed" : "loading";
