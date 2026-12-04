import { computed, ref } from 'vue'

/**
 * 无 total 字段列表的 offset 分页（记忆/知识管理接口只返回 items，见 ops/ai-contract.md §10.15/§10.19）：
 * 以「最近一次返回条数达到 pageSize」推断可能还有下一页；尾页恰好等于 pageSize 时
 * 下一页为空属已知取舍，可上一页返回。
 */
export function useOffsetPager(initialPageSize = 20) {
  const page = ref(1)
  const pageSize = ref(initialPageSize)
  /** 最近一次加载实际返回的条数，用于推断是否有下一页。 */
  const lastCount = ref(0)

  const offset = computed(() => (page.value - 1) * pageSize.value)
  const canPrev = computed(() => page.value > 1)
  const canNext = computed(() => lastCount.value >= pageSize.value)

  /** 记录本次加载返回条数。 */
  function update(itemCount: number) {
    lastCount.value = itemCount
  }

  /** 筛选条件变化时回到第一页。 */
  function reset() {
    page.value = 1
  }

  function prev() {
    if (canPrev.value) page.value -= 1
  }

  function next() {
    if (canNext.value) page.value += 1
  }

  function setPageSize(size: number) {
    pageSize.value = size
    page.value = 1
  }

  return { page, pageSize, offset, canPrev, canNext, update, reset, prev, next, setPageSize }
}
