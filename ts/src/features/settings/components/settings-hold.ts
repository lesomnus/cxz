const near = (left: number, right: number) => Math.abs(left - right) <= 1;
const maximumTop = (root: HTMLElement) =>
  Math.max(0, root.scrollHeight - root.clientHeight);

/** Something in the content, and how far down the content it is. */
type Place = { element: HTMLElement; top: number };

/**
 * Keeps what somebody looks at where it is in the viewport while the content
 * around it changes height. There is one rule: one thing is held, and whatever
 * moves it in the content moves the viewport by as much. What is held is
 *
 * - the topic that was gone to, at the top, until the reader does anything;
 * - what was pressed or typed in, until the reader scrolls;
 * - after a scroll, the last topic whose title is in view or above it: its
 *   title, or the first thing of it that is in view.
 *
 * The browser's own scroll anchoring is off here. It holds the first thing in
 * view, often the end of a topic that is still filling in, and what comes in
 * below that pushes the next topic out of view. WebKit has none at all.
 */
export function holdSettings(root: HTMLElement, content: HTMLElement) {
  const topics = [
    ...content.querySelectorAll<HTMLElement>("[data-settings-topic]"),
  ];
  let held:
    | {
        /** The thing held, then what it is in, for when it is replaced. */
        places: Place[];
        /** Where the viewport belongs. The content may yet be too short. */
        scrolled: number;
        /** How tall the content was. */
        tall: number;
      }
    | undefined;
  // On the way to a topic, which passes others.
  let travelling = false;
  // Being moved stops WebKit's scroll where it is, be it a key's, the wheel's or
  // a finger's momentum. The others go on to where it ends by then. So there it
  // is made up for once the reader's scroll ends.
  const interrupts =
    !CSS.supports("overflow-anchor", "none") && "onscrollend" in root;
  let gliding = false;
  let owed = 0;

  const topOf = (element: HTMLElement) =>
    root.scrollTop +
    element.getBoundingClientRect().top -
    root.getBoundingClientRect().top;
  const hold = (elements: HTMLElement[], scrolled = root.scrollTop) => {
    held = {
      places: elements.map((element) => ({ element, top: topOf(element) })),
      scrolled,
      tall: root.scrollHeight,
    };
  };
  /**
   * Whether the reader left where the viewport was put. The browser moves it
   * too: at the end of content that gets shorter, which may have grown again
   * by the time it is told here.
   */
  const left = () => {
    if (!held) return false;
    const { scrolled, tall } = held;
    if (near(root.scrollTop, Math.min(scrolled, maximumTop(root))))
      return false;
    const wasAtEnd = scrolled + root.clientHeight >= tall - 1;
    return !(
      wasAtEnd &&
      root.scrollTop < scrolled &&
      root.scrollHeight !== tall
    );
  };

  /** Holds what the reader sees, as the viewport is now. */
  const look = () => {
    const view = root.getBoundingClientRect();
    const bottomOf = (element: Element) =>
      element.getBoundingClientRect().bottom;
    const topic =
      topics
        .filter(
          (topic) =>
            bottomOf(topic.querySelector("header") ?? topic) <= view.bottom,
        )
        .at(-1) ?? topics[0];
    if (!topic) return;
    const elements = [topic];
    while (elements[0].getBoundingClientRect().top < view.top) {
      const next = [...elements[0].children].find(
        (child): child is HTMLElement =>
          child instanceof HTMLElement &&
          bottomOf(child) > view.top &&
          child.offsetHeight > 0 &&
          ["static", "relative"].includes(getComputedStyle(child).position),
      );
      if (!next) break;
      elements.unshift(next);
    }
    hold(elements);
  };

  /** What is left of what is held, and how far it moved in the content. */
  const moved = () => {
    const places = (held?.places ?? []).filter(
      ({ element }) => element.isConnected && element.getClientRects().length,
    );
    const by = places.length ? topOf(places[0].element) - places[0].top : 0;
    return { places, by };
  };

  /** Moves the viewport by as much. */
  const settle = () => {
    if (!held || gliding || !root.clientHeight) return;
    const { places, by } = moved();
    if (!places.length) return look();
    const from = travelling || !left() ? held.scrolled : root.scrollTop;
    const to = from + by;
    if (!near(to, from)) travelling = false;
    if (!travelling && !near(root.scrollTop, Math.min(to, maximumTop(root))))
      root.scrollTop = to;
    hold(
      places.map(({ element }) => element),
      to,
    );
  };

  const onScroll = () => {
    if (!root.clientHeight || !held) return;
    if (!left()) travelling = false;
    else if (travelling) return;
    else if (interrupts) {
      gliding = true;
      owed += moved().by;
      look();
    } else {
      settle();
      look();
    }
  };
  const onScrollEnd = () => {
    travelling = false;
    if (gliding) {
      gliding = false;
      settle();
      root.scrollTop += owed;
      owed = 0;
      look();
    } else if (left()) look();
  };
  const onUse = (event: Event) => {
    // One more turn of the wheel, or the same key again, does not end a scroll.
    if (gliding && (event.type === "wheel" || event.type === "keydown")) return;
    const used = event.target as Element;
    const topic = used.closest<HTMLElement>("[data-settings-topic]");
    travelling = gliding = false;
    owed = 0;
    // From where it is now, also if the content has just moved it there: the
    // press is to end on what it began on.
    if (event.type === "wheel" || !topic) return look();
    const elements: HTMLElement[] = [];
    for (let element: Element | null = used; element; ) {
      if (element instanceof HTMLElement) elements.push(element);
      element = element === topic ? null : element.parentElement;
    }
    hold(elements);
  };

  root.style.overflowAnchor = "none";
  // A resize is told with the next frame. What was pressed is elsewhere until
  // then for a pointer that is let go, and the click would be lost.
  const changed = new MutationObserver(settle);
  changed.observe(content, {
    childList: true,
    characterData: true,
    subtree: true,
  });
  root.addEventListener("scroll", onScroll, { passive: true });
  root.addEventListener("scrollend", onScrollEnd);
  const uses = ["wheel", "touchstart", "pointerdown", "keydown"];
  for (const use of uses) root.addEventListener(use, onUse, { passive: true });

  return {
    topics,
    /** To be called when anything in the content changed its size. */
    settle,
    /** Scrolls to a topic and holds it there, also while it is not that far down. */
    go(value: string, behavior: ScrollBehavior) {
      const topic = topics.find((it) => it.dataset.settingsTopic === value);
      if (!topic) return;
      const inset = root.firstElementChild
        ? parseFloat(getComputedStyle(root.firstElementChild).paddingTop) || 0
        : 0;
      const top = Math.max(0, topOf(topic) - inset);
      gliding = false;
      owed = 0;
      hold([topic], top);
      root.scrollTo({ top, behavior });
      travelling = !near(root.scrollTop, Math.min(top, maximumTop(root)));
    },
    release() {
      changed.disconnect();
      root.removeEventListener("scroll", onScroll);
      root.removeEventListener("scrollend", onScrollEnd);
      for (const use of uses) root.removeEventListener(use, onUse);
      root.style.overflowAnchor = "";
    },
  };
}
