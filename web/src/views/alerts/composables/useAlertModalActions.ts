import { reactive, type Ref } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import * as alertApi from '@/api/alert'

/**
 * 告警关闭/静默/转派/备注模态动作（批次 L4c-6 从 index.vue 提取——
 * 页面行数回落架构基线的内聚切分：表单状态与校验-提交语义同驻一处）。
 */
export function useAlertModalActions(deps: {
  selectedAlertId: Ref<string>
  runAction: (fn: () => Promise<unknown>, successMsg: string) => Promise<void>
  submitModalAction: (fn: () => Promise<unknown>, successMsg: string) => Promise<boolean>
}) {
  const closeForm = reactive({ resolution: '' })
  const silenceForm = reactive({ reason: '', duration_s: 3600 })
  const assignForm = reactive({ assignee_user_id: '', message: '' })
  const commentForm = reactive({ message: '' })

  async function beforeClose(): Promise<boolean> {
    if (!deps.selectedAlertId.value || !closeForm.resolution.trim()) {
      Message.warning('请填写处理结论')
      return false
    }
    const ok = await deps.submitModalAction(
      () => alertApi.closeAlert(deps.selectedAlertId.value, closeForm.resolution.trim()),
      '告警已关闭'
    )
    if (ok) closeForm.resolution = ''
    return ok
  }

  async function beforeSilence(): Promise<boolean> {
    if (!deps.selectedAlertId.value || !silenceForm.reason.trim()) {
      Message.warning('请填写静默原因')
      return false
    }
    return deps.submitModalAction(
      () =>
        alertApi.silenceAlert(
          deps.selectedAlertId.value,
          silenceForm.reason.trim(),
          silenceForm.duration_s
        ),
      '告警已静默'
    )
  }

  function onUnsilence() {
    if (!deps.selectedAlertId.value) return
    void deps.runAction(
      () => alertApi.unsilenceAlert(deps.selectedAlertId.value),
      '已取消静默'
    )
  }

  async function beforeAssign(): Promise<boolean> {
    if (!deps.selectedAlertId.value || !assignForm.assignee_user_id.trim()) {
      Message.warning('请填写处理人用户 ID')
      return false
    }
    return deps.submitModalAction(
      () =>
        alertApi.assignAlert(
          deps.selectedAlertId.value,
          assignForm.assignee_user_id.trim(),
          assignForm.message || undefined
        ),
      '转派成功'
    )
  }

  async function beforeComment(): Promise<boolean> {
    if (!deps.selectedAlertId.value || !commentForm.message.trim()) {
      Message.warning('请填写备注内容')
      return false
    }
    const ok = await deps.submitModalAction(
      () => alertApi.commentAlert(deps.selectedAlertId.value, commentForm.message.trim()),
      '备注已添加'
    )
    if (ok) commentForm.message = ''
    return ok
  }

  return {
    closeForm,
    silenceForm,
    assignForm,
    commentForm,
    beforeClose,
    beforeSilence,
    onUnsilence,
    beforeAssign,
    beforeComment
  }
}
