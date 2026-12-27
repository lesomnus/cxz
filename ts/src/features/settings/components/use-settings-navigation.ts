import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { SettingsTopic } from "#src/app/router.tsx";
import { holdSettings } from "./settings-hold";

// The embedding app knows which services it provides. Both a browser
// sandbox and the full settings stories can use an in-process transport.
export const HiddenSettingsTopics = createContext<readonly SettingsTopic[]>([]);

export function useSettingsNavigation(
  topic: SettingsTopic,
  reveal: () => void,
) {
  const hidden = useContext(HiddenSettingsTopics);
  const available = (value: string) => !hidden.some((item) => item === value);
  const target = available(topic) ? topic : "general";
  const viewport = useRef<HTMLDivElement>(null);
  const layout = useRef<HTMLDivElement>(null);
  const revealRef = useRef(reveal);
  revealRef.current = reveal;
  const [active, setActive] = useState<SettingsTopic>(target);
  const [compact, setCompact] = useState(true);
  const holding = useRef<ReturnType<typeof holdSettings>>(null);
  // Going to a topic waits for a frame that shows the form.
  const going = useRef(0);
  const choose = useCallback(
    (value: string, behavior: ScrollBehavior = "smooth") => {
      revealRef.current();
      cancelAnimationFrame(going.current);
      going.current = requestAnimationFrame(() =>
        holding.current?.go(
          value,
          matchMedia("(prefers-reduced-motion: reduce)").matches
            ? "auto"
            : behavior,
        ),
      );
    },
    [],
  );
  useLayoutEffect(() => {
    const root = viewport.current;
    const content = layout.current;
    if (!root || !content) return;
    const hold = (holding.current = holdSettings(root, content));
    const { topics } = hold;
    let frame = 0;
    const updateActive = () => {
      frame = 0;
      if (!root.clientHeight) return;
      const readingLine =
        root.getBoundingClientRect().top + root.clientHeight * 0.2;
      let current: HTMLElement | undefined = topics[0];
      for (const topic of topics) {
        if (topic.getBoundingClientRect().top <= readingLine) current = topic;
      }
      const maximum = root.scrollHeight - root.clientHeight;
      if (maximum > 0 && maximum - root.scrollTop <= 1) current = topics.at(-1);
      if (current) setActive(current.dataset.settingsTopic as SettingsTopic);
    };
    const resize = () => {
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
      hold.settle();
      updateActive();
    };
    const observer = new ResizeObserver(resize);
    for (const element of [root, content, ...topics]) observer.observe(element);
    const scroll = () => {
      if (!frame) frame = requestAnimationFrame(updateActive);
    };
    // Somebody may use the page before the frame that would go to a topic.
    const stay = () => cancelAnimationFrame(going.current);
    const uses = ["wheel", "touchstart", "pointerdown", "keydown"];
    root.addEventListener("scroll", scroll, { passive: true });
    for (const use of uses) root.addEventListener(use, stay, { passive: true });
    resize();
    return () => {
      hold.release();
      holding.current = null;
      observer.disconnect();
      root.removeEventListener("scroll", scroll);
      for (const use of uses) root.removeEventListener(use, stay);
      cancelAnimationFrame(frame);
      cancelAnimationFrame(going.current);
    };
  }, [hidden]);
  useLayoutEffect(() => {
    choose(target, "auto");
  }, [target, choose]);
  return { viewport, layout, active, compact, choose, available };
}

export type SettingsNavigation = ReturnType<typeof useSettingsNavigation>;
