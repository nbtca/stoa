// Watches remote video elements with one shared ResizeObserver and one shared
// IntersectionObserver, and reports which simulcast layer each one needs: none while it is
// off screen or the tab is hidden, otherwise one that fits its size.

/** -1 receives no video. */
export type Layer = -1 | 0 | 1;

/**
 * CSS pixels of width above which a tile asks for the high layer. Counting device pixels
 * instead would send every small tile on a 2x screen the high layer, at eight times the
 * bitrate of the low one.
 */
const highLayerWidth = 480;
const debounceMs = 100;

type Watch = {
  onLayer: (layer: Layer) => void;
  timer: ReturnType<typeof setTimeout> | undefined;
  layer: Layer | undefined;
  width: number;
  visible: boolean;
};

const watches = new Map<Element, Watch>();

function update(watch: Watch) {
  const shown = watch.visible && document.visibilityState === "visible" && watch.width > 0;
  const layer: Layer = !shown ? -1 : watch.width > highLayerWidth ? 1 : 0;
  clearTimeout(watch.timer);
  watch.timer = setTimeout(() => {
    if (watch.layer !== layer) {
      watch.layer = layer;
      watch.onLayer(layer);
    }
  }, debounceMs);
}

const sizes = new ResizeObserver((entries) => {
  for (const entry of entries) {
    const watch = watches.get(entry.target);
    const box = entry.contentBoxSize[0];
    if (watch && box) {
      watch.width = box.inlineSize;
      update(watch);
    }
  }
});

const views = new IntersectionObserver((entries) => {
  for (const entry of entries) {
    const watch = watches.get(entry.target);
    if (watch) {
      watch.visible = entry.isIntersecting;
      update(watch);
    }
  }
});

document.addEventListener("visibilitychange", () => {
  for (const watch of watches.values()) {
    update(watch);
  }
});

/** Calls onLayer whenever the layer el needs changes, and returns a function that stops watching. */
export function watchLayer(el: Element, onLayer: (layer: Layer) => void): () => void {
  watches.set(el, { onLayer, timer: undefined, layer: undefined, width: 0, visible: true });
  sizes.observe(el);
  views.observe(el);
  return () => {
    clearTimeout(watches.get(el)?.timer);
    watches.delete(el);
    sizes.unobserve(el);
    views.unobserve(el);
  };
}
