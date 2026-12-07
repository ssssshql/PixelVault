/* Inline SVG icon set. Kept local so the bundle has no icon-font dependency. */

interface Props {
  size?: number;
  className?: string;
}

const base = (size: number) => ({
  width: size,
  height: size,
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 2,
  strokeLinecap: "round" as const,
  strokeLinejoin: "round" as const,
});

export function IconMinimize({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M5 12h14" />
    </svg>
  );
}

export function IconMaximize({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="5" y="5" width="14" height="14" rx="1.5" />
    </svg>
  );
}

export function IconClose({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M6 6l12 12M18 6L6 18" />
    </svg>
  );
}

export function IconFolder({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
    </svg>
  );
}

export function IconPhoto({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <circle cx="8.5" cy="9.5" r="1.5" />
      <path d="M21 16l-5-5-4 4-2-2-5 5" />
    </svg>
  );
}

export function IconVideo({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="2" y="6" width="13" height="12" rx="2" />
      <path d="M15 10l6-3v10l-6-3" />
    </svg>
  );
}

export function IconUpload({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M12 16V4M7 9l5-5 5 5" />
      <path d="M4 16v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
    </svg>
  );
}

export function IconRefresh({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M21 12a9 9 0 1 1-2.64-6.36" />
      <path d="M21 4v5h-5" />
    </svg>
  );
}

export function IconLogout({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
      <path d="M16 17l5-5-5-5M21 12H9" />
    </svg>
  );
}

export function IconExternal({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M15 3h6v6M10 14L21 3" />
      <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
    </svg>
  );
}

export function IconCheck({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M20 6L9 17l-5-5" />
    </svg>
  );
}

export function IconKey({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <circle cx="7.5" cy="15.5" r="4.5" />
      <path d="M10.7 12.3L21 2M17 6l3 3M14 9l3 3" />
    </svg>
  );
}

export function IconSmartphone({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="6" y="2" width="12" height="20" rx="2.5" />
      <path d="M11 18h2" />
    </svg>
  );
}

export function IconList({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01" />
    </svg>
  );
}

export function IconPlus({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

export function IconTrash({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
    </svg>
  );
}

export function IconPlay({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <polygon points="6 4 20 12 6 20 6 4" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconChevronLeft({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M15 18l-6-6 6-6" />
    </svg>
  );
}

export function IconChevronRight({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M9 18l6-6-6-6" />
    </svg>
  );
}

export function IconGrid({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="3" y="3" width="7" height="7" rx="1.5" />
      <rect x="14" y="3" width="7" height="7" rx="1.5" />
      <rect x="3" y="14" width="7" height="7" rx="1.5" />
      <rect x="14" y="14" width="7" height="7" rx="1.5" />
    </svg>
  );
}

export function IconSync({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
      <path d="M3 3v5h5" />
      <path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16" />
      <path d="M16 16h5v5" />
    </svg>
  );
}

export function IconCloudOff({ size = 15, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M22.61 16.95A5 5 0 0 0 18 10h-1.26a8 8 0 0 0-7.05-6M5 5a8 8 0 0 0 4 15h9a5 5 0 0 0 1.7-.3" />
      <line x1="2" y1="2" x2="22" y2="22" />
    </svg>
  );
}

export function IconCompact({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <path d="M13 4v16" />
    </svg>
  );
}

export function IconDownload({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M12 4v12M7 11l5 5 5-5" />
      <path d="M4 18h16" />
    </svg>
  );
}

export function IconSun({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
    </svg>
  );
}

export function IconMoon({ size = 16, className }: Props) {
  return (
    <svg {...base(size)} className={className}>
      <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
    </svg>
  );
}

/* Original 4-petal pinwheel + aperture ring inspired by Google Photos,
   using rounded teardrop blades rotated around a clean center lens. */
export function IconGpixLogo({ size = 28, className }: Props) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" className={className}>
      {/* Top petal (Red) */}
      <path d="M16 3C19.6 3 22 5.4 22 9V14.5H16C13.5 14.5 11.8 12.6 11.8 10.2C11.8 6.2 13.4 3 16 3Z" fill="#EA4335" />
      {/* Right petal (Blue) */}
      <path d="M29 16C29 19.6 26.6 22 23 22H17.5V16C17.5 13.5 19.4 11.8 21.8 11.8C25.8 11.8 29 13.4 29 16Z" fill="#4285F4" />
      {/* Bottom petal (Green) */}
      <path d="M16 29C12.4 29 10 26.6 10 23V17.5H16C18.5 17.5 20.2 19.4 20.2 21.8C20.2 25.8 18.6 29 16 29Z" fill="#34A853" />
      {/* Left petal (Yellow) */}
      <path d="M3 16C3 12.4 5.4 10 9 10H14.5V16C14.5 18.5 12.6 20.2 10.2 20.2C6.2 20.2 3 18.6 3 16Z" fill="#FBBC04" />
      {/* Center aperture ring */}
      <circle cx="16" cy="16" r="4.2" fill="#FFFFFF" />
      <circle cx="16" cy="16" r="2.1" fill="#0B57D0" />
    </svg>
  );
}
