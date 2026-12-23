import { type ReactNode } from 'react';

export function ViewerMenuItem({
  icon,
  label,
  dimmed,
  destructive,
  toggled,
  disabled,
  static: isStatic,
  title,
  onClick,
}: {
  icon: ReactNode;
  label: ReactNode;
  dimmed?: boolean;
  destructive?: boolean;
  toggled?: boolean;
  disabled?: boolean;
  /** Informational row: same look as dimmed, no hover or click. */
  static?: boolean;
  /** Hover hint; use it to say why a disabled row is unavailable. */
  title?: string;
  onClick?: () => void;
}) {
  const labelColor = destructive
    ? 'text-red-600 dark:text-red-400'
    : dimmed
    ? 'text-zinc-500 dark:text-gray-400'
    : 'text-zinc-800 dark:text-gray-200';
  const iconColor = destructive
    ? 'text-red-500 dark:text-red-400'
    : dimmed
    ? 'text-zinc-400 dark:text-gray-500'
    : 'text-zinc-600 dark:text-gray-300';
  const rowClass = `flex w-full items-center gap-3 px-3 py-2 text-left ${
    toggled ? `bg-cyan-500/10 ${labelColor}` : labelColor
  }`;

  if (isStatic) {
    return (
      <div role="menuitem" aria-disabled="true" className={`${rowClass} cursor-default select-none`}>
        <span className={`flex h-5 w-5 shrink-0 items-center justify-center ${iconColor}`}>
          {icon}
        </span>
        <span className="flex-1 truncate">{label}</span>
      </div>
    );
  }

  const row = (
    <button
      // A toggle row shows its state only by colour; expose it to assistive tech.
      role={toggled === undefined ? 'menuitem' : 'menuitemcheckbox'}
      aria-checked={toggled === undefined ? undefined : toggled}
      disabled={disabled}
      title={title}
      onClick={onClick}
      className={`${rowClass} transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${
        toggled ? '' : 'hover:bg-zinc-100 dark:hover:bg-gray-800'
      }`}
    >
      <span className={`flex h-5 w-5 shrink-0 items-center justify-center ${iconColor}`}>
        {icon}
      </span>
      <span className="flex-1 truncate">{label}</span>
    </button>
  );

  // A disabled button swallows hover, so some browsers never show its title.
  // The wrapper carries the hint instead.
  if (disabled && title) {
    return (
      <span className="block" title={title}>
        {row}
      </span>
    );
  }
  return row;
}

/** Rule between menu groups; `role="separator"` keeps it out of the item count. */
export function MenuDivider() {
  return <div role="separator" className="my-1 h-px bg-zinc-200/70 dark:bg-gray-700/70" />;
}

/** Names the group of rows below it. */
export function MenuHeading({ children }: { children: ReactNode }) {
  return (
    <div role="presentation" className="px-3 pb-1 pt-2.5 text-[11px] font-medium text-zinc-500 dark:text-gray-400">
      {children}
    </div>
  );
}
