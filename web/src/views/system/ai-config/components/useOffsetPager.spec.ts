import { describe, expect, it } from 'vitest'
import { useOffsetPager } from './useOffsetPager'

describe('useOffsetPager', () => {
  it('starts at page 1 with no navigation available', () => {
    const pager = useOffsetPager(20)
    expect(pager.page.value).toBe(1)
    expect(pager.offset.value).toBe(0)
    expect(pager.canPrev.value).toBe(false)
    expect(pager.canNext.value).toBe(false)
  })

  it('infers a next page only when the last load filled the page', () => {
    const pager = useOffsetPager(20)
    pager.update(20)
    expect(pager.canNext.value).toBe(true)
    pager.update(7)
    expect(pager.canNext.value).toBe(false)
  })

  it('navigates forward and backward with correct offsets', () => {
    const pager = useOffsetPager(20)
    pager.update(20)
    pager.next()
    expect(pager.page.value).toBe(2)
    expect(pager.offset.value).toBe(20)
    expect(pager.canPrev.value).toBe(true)

    // 第二页不满员：不能再前进，但可以后退。
    pager.update(5)
    pager.next()
    expect(pager.page.value).toBe(2)

    pager.prev()
    expect(pager.page.value).toBe(1)
    expect(pager.offset.value).toBe(0)
    // 第一页再后退是 no-op。
    pager.prev()
    expect(pager.page.value).toBe(1)
  })

  it('reset returns to the first page', () => {
    const pager = useOffsetPager(20)
    pager.update(20)
    pager.next()
    pager.next()
    expect(pager.page.value).toBe(3)
    pager.reset()
    expect(pager.page.value).toBe(1)
  })

  it('setPageSize changes size and returns to the first page', () => {
    const pager = useOffsetPager(20)
    pager.update(20)
    pager.next()
    pager.setPageSize(50)
    expect(pager.pageSize.value).toBe(50)
    expect(pager.page.value).toBe(1)
    // 新页大小下 offset 重新计算。
    pager.update(50)
    pager.next()
    expect(pager.offset.value).toBe(50)
  })
})
