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
    // The section somebody is using, and where it was. The browser holds on to
    // what is at the top of the viewport, which may be an earlier section that
    // is still filling in: what was just clicked, and a menu it opened, would
    // go out of view.
    let held: { section: HTMLElement; top: number } | undefined;
    const topOf = (section: HTMLElement) => section.getBoundingClientRect().top;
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
      // Nor does an earlier section filling in push the last one out of view
      // of somebody who went to the end for it.
      else if (
        end !== undefined &&
        entries.some(({ target }) =>
          sections.slice(0, -1).includes(target as HTMLElement),
        )
      )
        root.scrollTop = end = maximumTop(root);
      else if (held && !near(topOf(held.section), held.top))
        root.scrollTop += topOf(held.section) - held.top;
      if (held) held.top = topOf(held.section);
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
          const { top, bottom } = held.section.getBoundingClientRect();
          const view = root.getBoundingClientRect();
          held.top = top;
          if (bottom <= view.top || top >= view.bottom) held = undefined;
        }
        anchor();
      }
      if (!frame) frame = requestAnimationFrame(updateActive);
    };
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
      const section =
        event.type !== "wheel" &&
        event.target instanceof Element &&
        event.target.closest<HTMLElement>("[data-settings-topic]");
      held = section ? { section, top: topOf(section) } : undefined;
      anchor();
    };
    const gestures = ["wheel", "touchstart", "pointerdown", "keydown"];
    for (const event of gestures)
      root.addEventListener(event, releaseTarget, { passive: true });
    resize();
    return () => {
      observer.disconnect();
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
