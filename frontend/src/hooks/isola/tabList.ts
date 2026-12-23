// The list behind the tab-count button: every open tab with its full title, for
// when the strip has no room for them. Imperative DOM like the strip itself.
import type { ContextMenuPalette } from './contextMenu';

export interface TabListEntry {
  id: number;
  label: string;
  url: string;
  active: boolean;
}

export interface TabListActions {
  onSwitch: (id: number) => void;
  onClose: (id: number) => void;
  onNew: () => void;
  hide: () => void;
}

export function buildTabList(pal: ContextMenuPalette, tabs: TabListEntry[], act: TabListActions): HTMLDivElement {
  const menu = document.createElement('div');
  menu.setAttribute('role', 'menu');
  menu.setAttribute('aria-label', 'Open tabs');
  Object.assign(menu.style, {
    position: 'fixed',
    zIndex: '9999',
    width: 'min(320px, calc(100vw - 16px))',
    maxHeight: '60vh',
    overflowY: 'auto',
    boxSizing: 'border-box',
    padding: '6px',
    borderRadius: '12px',
    background: pal.menuBg,
    border: `1px solid ${pal.menuBorder}`,
    boxShadow: pal.menuShadow,
    color: pal.menuText,
    fontFamily: 'system-ui, sans-serif',
    fontSize: '13px',
  });

  const button = (label: string) => {
    const b = document.createElement('button');
    b.type = 'button';
    Object.assign(b.style, {
      font: 'inherit',
      color: 'inherit',
      border: '0',
      background: 'transparent',
      cursor: 'pointer',
      borderRadius: '8px',
      minHeight: '36px',
    });
    b.textContent = label;
    b.onmouseenter = () => { b.style.background = pal.menuItemHoverBg; };
    b.onmouseleave = () => { b.style.background = b.dataset.rest ?? 'transparent'; };
    return b;
  };

  for (const t of tabs) {
    const row = document.createElement('div');
    row.style.display = 'flex';
    const open = button(t.label);
    open.setAttribute('role', 'menuitemradio');
    open.setAttribute('aria-checked', String(t.active));
    open.title = t.url || t.label;
    Object.assign(open.style, {
      flex: '1 1 auto',
      minWidth: '0',
      padding: '0 10px',
      textAlign: 'left',
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
    });
    if (t.active) {
      open.dataset.rest = pal.menuItemHoverBg;
      open.style.background = pal.menuItemHoverBg;
      open.style.fontWeight = '600';
    }
    open.onclick = () => { act.hide(); act.onSwitch(t.id); };
    const close = button('✕');
    close.setAttribute('role', 'menuitem');
    close.setAttribute('aria-label', `Close ${t.label}`);
    Object.assign(close.style, { flex: '0 0 36px', padding: '0', opacity: '0.7' });
    close.onclick = () => { act.hide(); act.onClose(t.id); };
    row.append(open, close);
    menu.appendChild(row);
  }

  const add = button('New tab');
  add.setAttribute('role', 'menuitem');
  Object.assign(add.style, {
    width: '100%',
    marginTop: '6px',
    padding: '0 10px',
    textAlign: 'left',
    borderTop: `1px solid ${pal.menuBorder}`,
    borderRadius: '0 0 8px 8px',
  });
  add.onclick = () => { act.hide(); act.onNew(); };
  menu.appendChild(add);

  menu.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const rows = Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitemradio"]')).concat(add);
    const i = rows.indexOf(document.activeElement as HTMLElement);
    const step = e.key === 'ArrowDown' ? 1 : -1;
    rows[(i + step + rows.length) % rows.length].focus();
  });
  return menu;
}
