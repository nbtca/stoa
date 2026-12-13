// Watches the rendered size of remote video elements with one shared ResizeObserver
// and reports which simulcast layer each one needs.

export type Layer = 0 | 1;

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
};

const watches = new Map<Element, Watch>();

const observer = new ResizeObserver((entries) => {
  for (const entry of entries) {
    const watch = watches.get(entry.target);
    const box = entry.contentBoxSize[0];
    if (!watch || !box) {
      continue;
    }
    const layer: Layer = box.inlineSize > highLayerWidth ? 1 : 0;
    clearTimeout(watch.timer);
    watch.timer = setTimeout(() => {
      if (watch.layer !== layer) {
        watch.layer = layer;
        watch.onLayer(layer);
      }
    }, debounceMs);
  }
});

/** Calls onLayer whenever the layer el needs changes, and returns a function that stops watching. */
export function watchLayer(el: Element, onLayer: (layer: Layer) => void): () => void {
  watches.set(el, { onLayer, timer: undefined, layer: undefined });
  observer.observe(el);
  return () => {
    clearTimeout(watches.get(el)?.timer);
    watches.delete(el);
    observer.unobserve(el);
  };
}
