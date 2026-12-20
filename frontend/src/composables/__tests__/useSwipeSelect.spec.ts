import { describe, it, expect } from 'vitest'

import { findRowIndexByDomPosition } from '../useSwipeSelect'

// 使用真实 DOM 匹配行，仅模拟 JSDOM 不提供的几何位置。这样同一组边界测试
// 可以覆盖桌面分区记录和旧表格，也能发现选择器漏掉其中一种布局的回归。
function makeScrollEl(rows: Array<{ index: number; top: number; bottom: number }>, records = false): Element {
  const root = document.createElement(records ? 'div' : 'tbody')
  for (const { index, top, bottom } of rows) {
    const row = document.createElement(records ? 'article' : 'tr')
    if (records) row.className = 'mac-record'
    row.dataset.index = String(index)
    row.getBoundingClientRect = () => new DOMRect(0, top, 100, bottom - top)
    root.appendChild(row)
  }
  return root
}

describe.each([false, true])('findRowIndexByDomPosition (Mac records = %s)', (records) => {
  // Variable row heights on purpose — the third row is taller.
  const rows = [
    { index: 0, top: 100, bottom: 200 },
    { index: 1, top: 200, bottom: 300 },
    { index: 2, top: 300, bottom: 450 }
  ]
  const el = makeScrollEl(rows, records)

  it('returns -1 when no rows are rendered', () => {
    expect(findRowIndexByDomPosition(makeScrollEl([], records), 250)).toBe(-1)
  })

  it('locates the row whose rect contains the Y coordinate', () => {
    expect(findRowIndexByDomPosition(el, 150)).toBe(0)
    expect(findRowIndexByDomPosition(el, 250)).toBe(1)
    expect(findRowIndexByDomPosition(el, 400)).toBe(2) // inside the tall row
  })

  it('clamps to the first/last row when Y is outside the rendered range', () => {
    expect(findRowIndexByDomPosition(el, 50)).toBe(0) // above the first row
    expect(findRowIndexByDomPosition(el, 999)).toBe(2) // below the last row
  })

  it('picks the closer row when Y falls in a gap between rows', () => {
    const gapped = makeScrollEl([
      { index: 0, top: 100, bottom: 180 },
      { index: 1, top: 220, bottom: 300 }
    ], records)
    expect(findRowIndexByDomPosition(gapped, 190)).toBe(0) // 10px from row0.bottom vs 30px from row1.top
    expect(findRowIndexByDomPosition(gapped, 215)).toBe(1) // 35px from row0.bottom vs 5px from row1.top
  })

  it('returns the data-index attribute value, not the array position', () => {
    const remapped = makeScrollEl([
      { index: 5, top: 100, bottom: 200 },
      { index: 9, top: 200, bottom: 300 }
    ], records)
    expect(findRowIndexByDomPosition(remapped, 150)).toBe(5)
    expect(findRowIndexByDomPosition(remapped, 250)).toBe(9)
  })
})
