import { useRef, useState } from 'react';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

import type { ConsoleEntry, CookieEntry, NetEntry } from '../../components/IsolaNetworkPanel';
import type { DocumentHeaders } from '../../lib/intel';
import { useIsolaMonitorEvents } from './useIsolaMonitorEvents';

let renders = 0;
let shown: NetEntry[] = [];

function Probe({ visible }: { visible: boolean }) {
  const [net, setNet] = useState<NetEntry[]>([]);
  const [, setConsole] = useState<ConsoleEntry[]>([]);
  const [, setCookies] = useState<CookieEntry[]>([]);
  const [, setHeaders] = useState<Record<string, DocumentHeaders>>({});
  useIsolaMonitorEvents(useRef<NetEntry[]>([]), setNet, useRef<ConsoleEntry[]>([]), setConsole, useRef<CookieEntry[]>([]), setCookies, setHeaders, visible);
  renders++;
  shown = net;
  return null;
}

const emit = (id: string) => window.dispatchEvent(new CustomEvent('isola-net', {
  detail: { id, url: `https://example.com/${id}`, m: 'GET', s: 200, t: 'Script' },
}));

beforeEach(() => {
  renders = 0;
  shown = [];
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

it('does not render for traffic while the panel is hidden, and catches up when it opens', () => {
  const { rerender } = render(<Probe visible={false} />);
  const before = renders;
  for (let i = 0; i < 10; i++) {
    act(() => { emit(`r${i}`); vi.advanceTimersByTime(60); });
  }
  expect(renders).toBe(before);

  rerender(<Probe visible />);
  expect(shown).toHaveLength(10);

  act(() => { emit('late'); vi.advanceTimersByTime(60); });
  expect(shown).toHaveLength(11);
});
