const paths = {
  mic: "M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3ZM5 11a7 7 0 0 0 14 0M12 18v3",
  micOff:
    "M15 9.5V6a3 3 0 0 0-5.7-1.3M9 9v3a3 3 0 0 0 4.8 2.4M5 11a7 7 0 0 0 11.5 5.4M19 11a7 7 0 0 1-.6 2.8M12 18v3M3 3l18 18",
  camera:
    "M4 7h11a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1ZM16 10.5l5-3v9l-5-3",
  cameraOff:
    "M9 7h6a1 1 0 0 1 1 1v4M16 16a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1M16 10.5l5-3v9l-3-1.8M3 3l18 18",
  hand: "M8 13V5.5a1.5 1.5 0 0 1 3 0V11M11 10V4a1.5 1.5 0 0 1 3 0v6M14 10V5.5a1.5 1.5 0 0 1 3 0V14a7 7 0 0 1-7 7h-.5a6 6 0 0 1-4.6-2.2L2.6 16a1.6 1.6 0 0 1 2.4-2l3 3",
  screen: "M3 5h18v11H3zM8 20h8M12 16v4",
  screenStop: "M3 5h18v11H3zM8 20h8M12 16v4M9.5 8.5l5 5M14.5 8.5l-5 5",
  people:
    "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7ZM2.5 20a6.5 6.5 0 0 1 13 0M16 4.3a3.5 3.5 0 0 1 0 6.4M18 14.5a6.5 6.5 0 0 1 3.5 5.5",
  chat: "M4 5h16v11H9l-5 4z",
  settings: "M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0M16 4v4M10 10v4M18 16v4",
  link: "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1",
  leave:
    "M3.5 13.5c4.7-4.7 12.3-4.7 17 0l-1.7 2.6a1 1 0 0 1-1.3.4l-2.6-1.3a1 1 0 0 1-.5-1v-1.6a10 10 0 0 0-4.8 0v1.6a1 1 0 0 1-.5 1l-2.6 1.3a1 1 0 0 1-1.3-.4z",
  end: "M5 5l14 14M19 5L5 19",
  chevronLeft: "M15 6l-6 6 6 6",
  chevronRight: "M9 6l6 6-6 6",
  pin: "M9 4h6l-1 6 3 3v1H7v-1l3-3zM12 14v6",
};

export type IconName = keyof typeof paths;

/** A 24-pixel stroke icon in the current text color, hidden from assistive technology. */
export function Icon({ name }: { name: IconName }) {
  return (
    <svg aria-hidden="true" className="icon" fill="none" viewBox="0 0 24 24">
      <path d={paths[name]} />
    </svg>
  );
}
