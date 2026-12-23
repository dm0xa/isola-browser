import { type ReactNode } from 'react';

/** Icon button in a docked panel's header; `label` is its name and its hint. */
export function PanelButton({ label, disabled, pressed, onClick, children }: {
  label: string;
  disabled?: boolean;
  /** Set for a toggle. */
  pressed?: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      aria-pressed={pressed}
      disabled={disabled}
      onClick={onClick}
      className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-zinc-600 transition-colors hover:bg-zinc-300 hover:text-zinc-900 disabled:opacity-40 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-white aria-pressed:bg-zinc-300 aria-pressed:text-zinc-900 dark:aria-pressed:bg-gray-700 dark:aria-pressed:text-white"
    >
      {children}
    </button>
  );
}
