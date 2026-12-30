// The console's icon set: a handful of stroke icons, one weight, drawn as
// inline SVG. Paths are from Lucide (ISC licence, see ui/THIRD_PARTY.md);
// no icon package is installed (ADR 0012). Those from "home" on were drawn
// for spec 035's menus, on the same 24-unit grid and weight.
const paths = {
  layers: (
    <>
      <path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z" />
      <path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65" />
      <path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65" />
    </>
  ),
  check: <path d="M20 6 9 17l-5-5" />,
  alert: (
    <>
      <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3" />
      <path d="M12 9v4" />
      <path d="M12 17h.01" />
    </>
  ),
  error: (
    <>
      <circle cx="12" cy="12" r="10" />
      <path d="m15 9-6 6" />
      <path d="m9 9 6 6" />
    </>
  ),
  progress: <path d="M21 12a9 9 0 1 1-6.219-8.56" />,
  unknown: (
    <>
      <circle cx="12" cy="12" r="10" />
      <path d="M12 16h.01" />
      <path d="M12 8v4" />
    </>
  ),
  external: (
    <>
      <path d="M15 3h6v6" />
      <path d="M10 14 21 3" />
      <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
    </>
  ),
  bell: (
    <>
      <path d="M10.268 21a2 2 0 0 0 3.464 0" />
      <path d="M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326" />
    </>
  ),
  plus: (
    <>
      <path d="M5 12h14" />
      <path d="M12 5v14" />
    </>
  ),
  home: <path d="M3 11l9-8 9 8v9a1 1 0 0 1-1 1h-5v-7H9v7H4a1 1 0 0 1-1-1z" />,
  overview: <path d="M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z" />,
  activity: <path d="M12 7v5l3 2M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18" />,
  person: <path d="M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8M4 21c0-7 16-7 16 0" />,
  people: <path d="M9 5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7M2.5 20c0-6.5 13-6.5 13 0M16 5.5a3.2 3.2 0 0 1 0 6M18 14.5c2.5.8 3.5 2.8 3.5 5.5" />,
  app: <path d="M12 3l8 4.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9" />,
  secret: <path d="M14 10a4 4 0 1 0-3.5 4L13 17h3v3h4v-3z" />,
  disk: <path d="M4 6c0-4 16-4 16 0v12c0 4-16 4-16 0zM4 6c0 4 16 4 16 0M4 12c0 4 16 4 16 0" />,
  approve: <path d="M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M8 12l3 3 5-6" />,
  delivery: <path d="M12 20V5M6 11l6-6 6 6" />,
  cost: <path d="M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M15 9c-4-3-7 1-5 3s5 0 4 3-4 2-5 0" />,
  settings: <path d="M4 7h10M18 7h2M4 17h2M10 17h10M16 5v4M8 15v4" />,
  node: <path d="M4 4h16v7H4zM4 13h16v7H4zM8 7.5v.01M8 16.5v.01" />,
  template: <path d="M8 8h12v12H8zM4 16V4h12" />,
  list: <path d="M4 6h16M4 12h16M4 18h10" />,
  chart: <path d="M4 4v16h16M8 16l4-5 3 3 5-7" />,
  network: <path d="M6 6h.01M18 6h.01M12 18h.01M6 6h12M6 6l6 12 6-12" />,
  terminal: <path d="M5 7l5 5-5 5M13 17h6" />,
  build: <path d="M14 7l3-3 3 3-3 3zM15 9l-9 9a2 2 0 0 1-3-3l9-9" />,
  search: <path d="M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14M16 16l4 4" />,
  previous: <path d="M15 5l-7 7 7 7" />,
  next: <path d="M9 5l7 7-7 7" />,
  close: <path d="M6 6l12 12M18 6L6 18" />,
  open: <path d="M14 4h6v6M20 4l-8 8M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />,
  menu: <path d="M4 7h16M4 12h16M4 17h16" />,
  eye: <path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6" />,
  eyeOff: <path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12M4 20 20 4" />,
  dots: <path d="M5 12h.01M12 12h.01M19 12h.01" />,
  grip: <path d="M5 9h14M5 15h14" />,
  down: <path d="M6 9l6 6 6-6" />,
  back: <path d="M19 12H5M11 6l-6 6 6 6" />,
} as const;

export type IconName = keyof typeof paths;

export function Icon({ name, size = 14, className }: { name: IconName; size?: number; className?: string | undefined }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      className={className}
    >
      {paths[name]}
    </svg>
  );
}
