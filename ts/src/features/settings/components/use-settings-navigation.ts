import { useCallback, useLayoutEffect, useRef, useState } from "react";
import type { SettingsTopic } from "#src/app/router.tsx";

const maximumTop = (root: HTMLDivElement) =>
  Math.max(0, root.scrollHeight - root.clientHeight);
const near = (left: number, right: number) => Math.abs(left - right) <= 1;

/** Where the viewport is when a topic is at its top, as far as it scrolls. */
function topicTop(
  root: HTMLDivElement,
  content: HTMLDivElement,
  value: string,
) {
  const section = content.querySelector<HTMLElement>(
    `[data-settings-topic="${value}"]`,
  );
  if (!section) return;
  const inset = root.firstElementChild
    ? parseFloat(getComputedStyle(root.firstElementChild).paddingTop) || 0
    : 0;
  const top =
    root.scrollTop +
    section.getBoundingClientRect().top -
    root.getBoundingClientRect().top -
    inset;
  return Math.min(Math.max(0, top), maximumTop(root));
}

export function useSettingsNavigation(
  topic: SettingsTopic,
  reveal: () => void,
) {
  const viewport = useRef<HTMLDivElement>(null);
  const layout = useRef<HTMLDivElement>(null);
  const revealRef = useRef(reveal);
  revealRef.current = reveal;
  const [active, setActive] = useState<SettingsTopic>(topic);
  const [compact, setCompact] = useState(true);
  const target = useRef<string | null>(topic);
  // Where this hook last put the viewport, and whether it is still on its way.
  const placed = useRef(0);
  const moving = useRef(false);
  const place = useCallback((value: string, behavior: ScrollBehavior) => {
    const root = viewport.current;
    const content = layout.current;
    if (!root || !content) return;
    const top = topicTop(root, content, value);
    if (top === undefined) return;
    placed.current = top;
    root.style.overflowAnchor = "none";
    root.scrollTo({ top, behavior });
    moving.current = !near(root.scrollTop, top);
  }, []);
  const choose = useCallback(
    (value: string, behavior: ScrollBehavior = "smooth") => {
      target.current = value;
      moving.current = true;
      revealRef.current();
      requestAnimationFrame(() => {
        // Somebody may have used the page before this frame.
        if (target.current !== value) return;
        place(
          value,
          matchMedia("(prefers-reduced-motion: reduce)").matches
            ? "auto"
            : behavior,
        );
      });
    },
    [place],
  );
  useLayoutEffect(() => {
    const root = viewport.current;
    const content = layout.current;
    if (!root || !content) return;
    const sections = [
      ...content.querySelectorAll<HTMLElement>("[data-settings-topic]"),
    ];
    let frame = 0;
    // The end as it was when the viewport was last at it, while it stays there.
    let end: number | undefined;
    // What somebody is using, and where in the content it was. The browser holds
    // on to what is at the top of the viewport, which may be an earlier section
    // that is still filling in: what was just clicked, and a menu it opened,
    // would go out of view. Its section stands in once it is gone itself.
    let held:
      | {
          places: { element: HTMLElement; top: number }[];
          /** Where the reader, or this hook, left the viewport. */
          scrolled: number;
        }
      | undefined;
    // In the content, as a scroll event may come after the content grew above.
    // Where it is in the viewport then says nothing about the scroll.
    const topOf = (element: HTMLElement) =>
      root.scrollTop + element.getBoundingClientRect().top;
    const hold = (elements: HTMLElement[]) => {
      held = {
        places: elements.map((element) => ({ element, top: topOf(element) })),
        scrolled: root.scrollTop,
      };
    };
    // At the end of content that got shorter the browser moves the viewport
    // itself, which is not the reader scrolling.
    const follow = () => {
      if (!held) return;
      const { element, top } = held.places.at(-1)!;
      if (!near(root.scrollTop, maximumTop(root)) || topOf(element) >= top - 1)
        held.scrolled = root.scrollTop;
    };
    const keep = () => {
      if (!held) return;
      follow();
      const places = held.places.filter(
        ({ element }) => element.isConnected && element.getClientRects().length,
      );
      if (!places.length) {
        held = undefined;
        return;
      }
      const top = held.scrolled + topOf(places[0].element) - places[0].top;
      if (!near(top, root.scrollTop)) root.scrollTop = top;
      hold(places.map(({ element }) => element));
    };
    // The browser follows content that grows by moving the viewport, by part of
    // it when it grows in several places. That would pass for the reader leaving,
    // so it does not while the viewport is kept in place here.
    const anchor = () => {
      root.style.overflowAnchor =
        target.current || end !== undefined || held ? "none" : "";
    };
    const updateActive = () => {
      frame = 0;
      if (!root.clientHeight) return;
      const readingLine =
        root.getBoundingClientRect().top + root.clientHeight * 0.2;
      let current: HTMLElement | undefined = sections[0];
      for (const section of sections) {
        if (section.getBoundingClientRect().top <= readingLine)
          current = section;
      }
      const maximum = maximumTop(root);
      if (maximum > 0 && near(maximum, root.scrollTop))
        current = sections.at(-1);
      if (current) setActive(current.dataset.settingsTopic as SettingsTopic);
    };
    const resize = (entries: ResizeObserverEntry[] = []) => {
      if (!root.clientWidth) {
        setCompact(true);
        return;
      }
      const menu = content.querySelector<HTMLElement>(
        "[data-settings-navigation]",
      );
      if (menu)
        setCompact(
          menu.getBoundingClientRect().left < root.getBoundingClientRect().left,
        );
      // Remote settings can grow earlier sections after a deep-link scroll.
      // Keep the chosen topic anchored until the user navigates the viewport.
      if (target.current) place(target.current, "auto");
      else if (held) keep();
      // Nor does an earlier section filling in push the last one out of view
      // of somebody who went to the end for it.
      else if (
        end !== undefined &&
        entries.some(({ target }) =>
          sections.slice(0, -1).includes(target as HTMLElement),
        )
      )
        root.scrollTop = end = maximumTop(root);
      updateActive();
    };
    const scroll = () => {
      if (root.clientHeight) {
        const { scrollTop } = root;
        const maximum = maximumTop(root);
        // The content may have grown again since the scroll this reports.
        if (maximum > 0 && near(maximum, scrollTop)) end = maximum;
        else if (end === undefined || !near(end, scrollTop)) end = undefined;
        // Not every way of scrolling is a gesture on the viewport: the
        // scrollbar's thumb is beside it. Being elsewhere than the topic is
        // having left it.
        if (
          target.current &&
          !moving.current &&
          !near(scrollTop, placed.current) &&
          !near(scrollTop, topicTop(root, content, target.current) ?? scrollTop)
        )
          target.current = null;
        if (held) {
          // Where it is once `keep` has made up for what grew since.
          follow();
          const { element, top } = held.places.at(-1)!;
          const view = root.getBoundingClientRect();
          const above = top - held.scrolled;
          if (above + element.offsetHeight <= view.top || above >= view.bottom)
            held = undefined;
        }
        anchor();
      }
      if (!frame) frame = requestAnimationFrame(updateActive);
    };
    // A resize is told with the next frame. What was pressed is elsewhere until
    // then for a pointer that is let go, and the click would be lost.
    const changed = new MutationObserver(() => {
      if (!root.clientHeight) return;
      if (target.current) {
        const top = topicTop(root, content, target.current);
        if (top !== undefined && !near(top, placed.current))
          place(target.current, "auto");
      } else keep();
    });
    changed.observe(content, {
      childList: true,
      characterData: true,
      subtree: true,
    });
    const observer = new ResizeObserver(resize);
    observer.observe(root);
    observer.observe(content);
    for (const section of sections) observer.observe(section);
    root.addEventListener("scroll", scroll, { passive: true });
    const arrived = () => {
      moving.current = false;
    };
    root.addEventListener("scrollend", arrived);
    const releaseTarget = (event: Event) => {
      target.current = null;
      held = undefined;
      const used = event.target;
      if (event.type !== "wheel" && used instanceof Element) {
        const section = used.closest<HTMLElement>("[data-settings-topic]");
        const control = used.closest<HTMLElement>("tr, button, input, label");
        if (section)
          hold(
            control && control !== section && section.contains(control)
              ? [control, section]
              : [section],
          );
      }
      anchor();
    };
    const gestures = ["wheel", "touchstart", "pointerdown", "keydown"];
    for (const event of gestures)
      root.addEventListener(event, releaseTarget, { passive: true });
    resize();
    return () => {
      observer.disconnect();
      changed.disconnect();
      root.removeEventListener("scroll", scroll);
      root.removeEventListener("scrollend", arrived);
      for (const event of gestures)
        root.removeEventListener(event, releaseTarget);
      cancelAnimationFrame(frame);
    };
  }, [place]);
  useLayoutEffect(() => {
    choose(topic, "auto");
  }, [topic, choose]);
  return { viewport, layout, active, compact, choose };
}

export type SettingsNavigation = ReturnType<typeof useSettingsNavigation>;
