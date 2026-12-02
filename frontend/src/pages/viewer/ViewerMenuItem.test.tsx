import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';

import { ViewerMenuItem } from './ViewerMenuItem';

afterEach(cleanup);

describe('ViewerMenuItem', () => {
  it('is named by its label', () => {
    render(<ViewerMenuItem icon={<svg aria-hidden="true" />} label="Share session link" onClick={() => {}} />);
    expect(screen.getByRole('menuitem', { name: 'Share session link' })).toBeTruthy();
  });

  it('exposes a toggle row as a checkbox item with its state', () => {
    const { rerender } = render(
      <ViewerMenuItem icon={null} label="Show network panel" toggled={false} onClick={() => {}} />,
    );
    const item = screen.getByRole('menuitemcheckbox', { name: 'Show network panel' });
    expect(item.getAttribute('aria-checked')).toBe('false');
    rerender(<ViewerMenuItem icon={null} label="Show network panel" toggled onClick={() => {}} />);
    expect(screen.getByRole('menuitemcheckbox', { name: 'Show network panel' }).getAttribute('aria-checked')).toBe('true');
  });
});
