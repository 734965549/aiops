// @vitest-environment jsdom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ChatMessageImages from './ChatMessageImages.vue'

// 分享页（SharedSession）与普通对话用户消息共用同一渲染组件。
// Arco Image 在 jsdom 中经内部加载链渲染 src，这里钉住稳定契约：
// 每张图一个 arco-image 容器、alt 文案按数组顺序编号、空数组不渲染。
describe('ChatMessageImages', () => {
  it('renders one image container per entry with ordered alt text', () => {
    const images = ['data:image/png;base64,AAA', 'data:image/jpeg;base64,BBB', 'data:image/webp;base64,CCC']
    const wrapper = mount(ChatMessageImages, { props: { images } })
    const containers = wrapper.findAll('.arco-image')
    expect(containers).toHaveLength(3)
    const alts = wrapper.findAll('.arco-image-img').map((img) => img.attributes('alt'))
    expect(alts).toEqual(['附图 1', '附图 2', '附图 3'])
  })

  it('renders no image container for an empty list', () => {
    const wrapper = mount(ChatMessageImages, { props: { images: [] } })
    expect(wrapper.findAll('.arco-image')).toHaveLength(0)
  })
})
