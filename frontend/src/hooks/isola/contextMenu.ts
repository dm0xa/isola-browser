// The viewer's right-click menu. Imperative DOM like the tab strip: it sits on
// top of the stream and must not re-render with it.

export interface ContextMenuPalette {
  menuBg: string;
  menuBorder: string;
  menuText: string;
  menuItemHoverBg: string;
  menuShadow: string;
}

export interface ContextMenuAction {
  label: string;
  run: () => void;
}

export interface ContextMenuIcon extends ContextMenuAction {
  /** Inner markup of a 24x24 stroked icon. */
  svg: string;
}

export const SCREENSHOT_ICON =
  '<path d="M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3z"/><circle cx="12" cy="13" r="3"/>';
export const WHOLE_PAGE_ICON =
  '<rect x="6" y="2" width="12" height="20" rx="2"/><path d="M12 6v12M9.5 8.5 12 6l2.5 2.5M9.5 15.5 12 18l2.5-2.5"/>';

/** Builds the menu: text rows, then the rarely used actions as one row of icons. */
export function buildContextMenu(
  pal: ContextMenuPalette,
  items: ContextMenuAction[],
  icons: ContextMenuIcon[],
  hide: () => void,
): HTMLDivElement {
  const menu = document.createElement('div');
  menu.style.position = 'fixed';
  menu.style.zIndex = '9999';
  menu.style.minWidth = '160px';
  menu.style.background = pal.menuBg;
  menu.style.border = `1px solid ${pal.menuBorder}`;
  menu.style.borderRadius = '8px';
  menu.style.padding = '4px';
  menu.style.boxShadow = pal.menuShadow;
  menu.style.fontFamily = 'system-ui, sans-serif';
  menu.style.fontSize = '13px';
  menu.style.color = pal.menuText;

  const wire = (el: HTMLElement, run: () => void) => {
    el.style.borderRadius = '5px';
    el.style.cursor = 'pointer';
    el.onmouseenter = () => { el.style.background = pal.menuItemHoverBg; };
    el.onmouseleave = () => { el.style.background = 'transparent'; };
    el.onmousedown = (e) => {
      e.preventDefault();
      e.stopPropagation();
      hide();
      run();
    };
  };

  for (const { label, run } of items) {
    const el = document.createElement('div');
    el.textContent = label;
    el.style.padding = '7px 12px';
    wire(el, run);
    menu.appendChild(el);
  }
  if (icons.length > 0) {
    const row = document.createElement('div');
    row.style.display = 'flex';
    row.style.gap = '2px';
    row.style.margin = '4px 0 0';
    row.style.padding = '4px 4px 0';
    row.style.borderTop = `1px solid ${pal.menuBorder}`;
    for (const { label, run, svg } of icons) {
      const el = document.createElement('div');
      el.title = label;
      el.setAttribute('role', 'button');
      el.setAttribute('aria-label', label);
      el.style.display = 'flex';
      el.style.padding = '7px 8px';
      el.innerHTML = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${svg}</svg>`;
      wire(el, run);
      row.appendChild(el);
    }
    menu.appendChild(row);
  }
  return menu;
}

/** Places an attached menu at the pointer, moved as needed to stay on screen. */
export function placeContextMenu(menu: HTMLElement, x: number, y: number) {
  const { width, height } = menu.getBoundingClientRect();
  menu.style.left = `${Math.max(0, Math.min(x, window.innerWidth - width - 4))}px`;
  menu.style.top = `${Math.max(0, Math.min(y, window.innerHeight - height - 4))}px`;
}
