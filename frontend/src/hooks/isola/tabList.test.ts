import { describe, expect, it, vi } from 'vitest';
import type { ContextMenuPalette } from './contextMenu';
import { buildTabList } from './tabList';

const tabs = [
  { id: 1, label: 'Tickets', url: 'https://a.example/', active: false },
  { id: 2, label: 'Harbour map', url: 'https://b.example/', active: true },
];
const actions = () => ({ onSwitch: vi.fn(), onClose: vi.fn(), onNew: vi.fn(), hide: vi.fn() });
const press = (menu: HTMLElement, key: string) =>
  menu.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));

describe('buildTabList', () => {
  it('lists every tab with its full title and marks the open one', () => {
    const rows = [...buildTabList({} as ContextMenuPalette, tabs, actions()).querySelectorAll('[role="menuitemradio"]')];
    expect(rows.map((r) => r.textContent)).toEqual(['Tickets', 'Harbour map']);
    expect(rows.map((r) => r.getAttribute('aria-checked'))).toEqual(['false', 'true']);
  });

  it('switches, closes and opens tabs, closing the list each time', () => {
    const act = actions();
    const menu = buildTabList({} as ContextMenuPalette, tabs, act);
    menu.querySelector<HTMLElement>('[role="menuitemradio"]')!.click();
    menu.querySelector<HTMLElement>('[aria-label="Close Harbour map"]')!.click();
    (menu.lastElementChild as HTMLElement).click();
    expect(act.onSwitch).toHaveBeenCalledWith(1);
    expect(act.onClose).toHaveBeenCalledWith(2);
    expect(act.onNew).toHaveBeenCalledOnce();
    expect(act.hide).toHaveBeenCalledTimes(3);
  });

  it('moves through the rows with the arrow keys and wraps', () => {
    const menu = buildTabList({} as ContextMenuPalette, tabs, actions());
    document.body.appendChild(menu);
    menu.querySelector<HTMLElement>('[role="menuitemradio"]')!.focus();
    press(menu, 'ArrowDown');
    expect(document.activeElement?.textContent).toBe('Harbour map');
    press(menu, 'ArrowDown');
    expect(document.activeElement?.textContent).toBe('New tab');
    press(menu, 'ArrowDown');
    expect(document.activeElement?.textContent).toBe('Tickets');
    menu.remove();
  });
});
