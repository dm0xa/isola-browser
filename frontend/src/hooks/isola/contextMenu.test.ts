import { afterEach, describe, expect, it, vi } from 'vitest';
import { buildContextMenu, placeContextMenu, SCREENSHOT_ICON, WHOLE_PAGE_ICON } from './contextMenu';

const pal = { menuBg: '#fff', menuBorder: '#eee', menuText: '#000', menuItemHoverBg: '#ddd', menuShadow: 'none' };

afterEach(() => { document.body.innerHTML = ''; });

describe('context menu', () => {
  it('keeps the text rows and puts the screenshots in one row of named icons', () => {
    const order: string[] = [];
    const hide = vi.fn(() => { order.push('hide'); });
    const whole = vi.fn(() => { order.push('whole'); });
    const menu = buildContextMenu(
      pal,
      ['Copy', 'Paste', 'Select all', 'Open link in new tab'].map((label) => ({ label, run: () => {} })),
      [{ label: 'Save screenshot', svg: SCREENSHOT_ICON, run: () => {} }, { label: 'Save whole page', svg: WHOLE_PAGE_ICON, run: whole }],
      hide,
    );
    expect([...menu.children].map((el) => el.textContent)).toEqual(['Copy', 'Paste', 'Select all', 'Open link in new tab', '']);
    const icons = [...menu.querySelectorAll<HTMLElement>('[role=button]')];
    expect(icons.map((el) => el.title)).toEqual(['Save screenshot', 'Save whole page']);
    icons[1].dispatchEvent(new MouseEvent('mousedown'));
    expect(order).toEqual(['hide', 'whole']);
  });

  it('has no icon row without screenshots', () => {
    const menu = buildContextMenu(pal, [{ label: 'Copy', run: () => {} }], [], () => {});
    expect(menu.children).toHaveLength(1);
  });

  it('stays on screen near the bottom right corner', () => {
    const menu = document.body.appendChild(document.createElement('div'));
    menu.getBoundingClientRect = () => ({ width: 170, height: 200 }) as DOMRect;
    placeContextMenu(menu, window.innerWidth - 5, window.innerHeight - 5);
    expect(menu.style.left).toBe(`${window.innerWidth - 174}px`);
    expect(menu.style.top).toBe(`${window.innerHeight - 204}px`);
    placeContextMenu(menu, 10, 20);
    expect([menu.style.left, menu.style.top]).toEqual(['10px', '20px']);
  });
});
