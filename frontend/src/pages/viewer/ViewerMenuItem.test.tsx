import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';

import { MenuDivider, ViewerMenuItem } from './ViewerMenuItem';

afterEach(cleanup);

describe('ViewerMenuItem', () => {
  it('is named by its label', () => {
    render(<ViewerMenuItem icon={<svg aria-hidden="true" />} label="Copy share link" onClick={() => {}} />);
    expect(screen.getByRole('menuitem', { name: 'Copy share link' })).toBeTruthy();
  });

  it('exposes a toggle row as a checkbox item with its state', () => {
    const { rerender } = render(
      <ViewerMenuItem icon={null} label="Network panel" toggled={false} onClick={() => {}} />,
    );
    const item = screen.getByRole('menuitemcheckbox', { name: 'Network panel' });
    expect(item.getAttribute('aria-checked')).toBe('false');
    rerender(<ViewerMenuItem icon={null} label="Network panel" toggled onClick={() => {}} />);
    expect(screen.getByRole('menuitemcheckbox', { name: 'Network panel' }).getAttribute('aria-checked')).toBe('true');
  });

  it('keeps a disabled row explainable on hover', () => {
    render(
      <ViewerMenuItem
        icon={null}
        label="Saved files"
        disabled
        title="Record resources first to save files here"
        onClick={() => {}}
      />,
    );
    const row = screen.getByRole('menuitem', { name: 'Saved files' });
    expect(row).toBeDisabled();
    // The row's wrapper carries the hint, so browsers that ignore hover on a
    // disabled button still show it.
    expect(row.parentElement?.getAttribute('title')).toBe('Record resources first to save files here');
  });

  it('marks a group rule as a separator', () => {
    render(<MenuDivider />);
    expect(screen.getByRole('separator')).toBeTruthy();
  });
});
