<template>
  <div class="step-editor">
    <div
      v-for="(step, index) in modelValue"
      :key="index"
      class="step-card"
    >
      <div class="step-head">
        <span class="step-order">步骤 {{ index + 1 }}</span>
        <a-input
          v-model="step.name"
          class="step-name"
          placeholder="步骤名称（必填）"
        />
        <a-space :size="4">
          <a-button
            type="text"
            size="mini"
            :disabled="index === 0"
            @click="move(index, -1)"
          >
            <template #icon>
              <icon-arrow-up />
            </template>
          </a-button>
          <a-button
            type="text"
            size="mini"
            :disabled="index === modelValue.length - 1"
            @click="move(index, 1)"
          >
            <template #icon>
              <icon-arrow-down />
            </template>
          </a-button>
          <a-popconfirm
            content="确定移除该步骤？"
            @ok="remove(index)"
          >
            <a-button
              type="text"
              size="mini"
              status="danger"
              :disabled="modelValue.length <= 1"
            >
              <template #icon>
                <icon-delete />
              </template>
            </a-button>
          </a-popconfirm>
        </a-space>
      </div>
      <div class="step-grid">
        <a-form-item label="动作类型">
          <a-select v-model="step.action_type">
            <a-option
              v-for="t in ACTION_TYPES"
              :key="t"
              :value="t"
            >
              {{ t }}
            </a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="风险等级">
          <a-select v-model="step.risk_level">
            <a-option
              v-for="r in RISK_LEVELS"
              :key="r"
              :value="r"
            >
              {{ r }}
            </a-option>
          </a-select>
        </a-form-item>
        <a-form-item label="超时（秒）">
          <a-input-number
            v-model="step.timeout_seconds"
            :min="1"
            placeholder="默认 300"
          />
        </a-form-item>
        <a-form-item label="Dry-run">
          <a-space>
            <a-checkbox v-model="step.dry_run_supported">
              支持
            </a-checkbox>
            <a-checkbox
              v-model="step.default_dry_run"
              :disabled="!step.dry_run_supported"
            >
              默认开启
            </a-checkbox>
          </a-space>
        </a-form-item>
      </div>
      <a-collapse :bordered="false">
        <a-collapse-item
          header="Agent 展开与高级参数"
          :key="`adv-${index}`"
        >
          <a-form-item label="Command Spec ID">
            <a-input
              v-model="step.command_spec_id"
              placeholder="留空 = 该步骤不可 Agent 展开"
            />
          </a-form-item>
          <div class="step-grid">
            <a-form-item label="介体类型">
              <a-select
                v-model="step.medium_type"
                allow-clear
                placeholder="不指定"
              >
                <a-option
                  v-for="t in MEDIUM_TYPES"
                  :key="t"
                  :value="t"
                >
                  {{ t }}
                </a-option>
              </a-select>
            </a-form-item>
            <a-form-item label="介体环境">
              <a-input
                v-model="step.medium_environment"
                placeholder="可选，如 prod"
              />
            </a-form-item>
            <a-form-item label="介体 Region">
              <a-input
                v-model="step.medium_region"
                placeholder="可选，如 cn-north-4"
              />
            </a-form-item>
            <a-form-item label="介体网络区">
              <a-input
                v-model="step.medium_network_zone"
                placeholder="可选，如 dmz"
              />
            </a-form-item>
            <a-form-item label="介体能力">
              <a-input
                v-model="step.medium_capabilities"
                placeholder="逗号分隔，依赖介体类型"
              />
            </a-form-item>
            <a-form-item label="依赖步骤">
              <a-input
                v-model="step.depends_on_text"
                placeholder="逗号分隔步骤序号，如 1, 2；空=顺序执行"
              />
            </a-form-item>
            <a-form-item label="失败策略">
              <a-checkbox v-model="step.continue_on_fail">
                失败容忍（continue_on_fail）
              </a-checkbox>
              <template #extra>
                该步骤失败不阻断下游、不使任务失败；失败仍如实显示在步骤状态与任务摘要中。
              </template>
            </a-form-item>
          </div>
          <a-form-item label="执行条件（JSON 对象，可空）">
            <a-textarea
              v-model="step.condition_text"
              :auto-size="{ minRows: 2, maxRows: 6 }"
              placeholder='{"path":"steps.1.output.exit_code","op":"eq","value":0}'
            />
            <template #extra>
              条件为 false 或求值出错时该步骤被跳过（skipped）。闭集语法：all/any/not 组合；叶子 path 仅限
              steps.&lt;序号&gt;.status 或 steps.&lt;序号&gt;.output.&lt;字段&gt;，op 为 eq/neq/lt/lte/gt/gte/contains/exists；
              只能引用本步骤的传递依赖步骤。条件只影响调度，永不进入命令构造。
            </template>
          </a-form-item>
          <a-form-item label="参数 schema（JSON 对象，可空）">
            <a-textarea
              v-model="step.parameter_schema_text"
              :auto-size="{ minRows: 2, maxRows: 6 }"
              placeholder='{"type":"object","properties":{...}}'
            />
          </a-form-item>
          <a-form-item label="默认参数（JSON 对象，可空）">
            <a-textarea
              v-model="step.default_parameters_text"
              :auto-size="{ minRows: 2, maxRows: 5 }"
            />
          </a-form-item>
          <a-form-item label="回滚计划（JSON 对象，可空）">
            <a-textarea
              v-model="step.rollback_plan_text"
              :auto-size="{ minRows: 2, maxRows: 5 }"
            />
          </a-form-item>
        </a-collapse-item>
      </a-collapse>
    </div>
    <a-button
      long
      type="dashed"
      @click="add"
    >
      <template #icon>
        <icon-plus />
      </template>
      添加步骤
    </a-button>
  </div>
</template>

<script setup lang="ts">
import { IconArrowDown, IconArrowUp, IconDelete, IconPlus } from '@arco-design/web-vue/es/icon'
import {
  ACTION_TYPES,
  MEDIUM_TYPES,
  RISK_LEVELS,
  emptyStep,
  orderMapForMove,
  orderMapForRemove,
  remapStepReferences,
  type StepFormState
} from './runbookFormLogic'

const props = defineProps<{
  modelValue: StepFormState[]
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: StepFormState[]): void
}>()

function commit(next: StepFormState[]) {
  emit('update:modelValue', next)
}

function add() {
  commit([...props.modelValue, emptyStep()])
}

// 步骤序号即 depends_on/condition 的引用键：移动/删除必须同步重映射全部引用，
// 否则引用会静默指向别的步骤（见 runbookFormLogic.remapStepReferences）。
function remove(index: number) {
  const next = props.modelValue.slice()
  next.splice(index, 1)
  commit(remapStepReferences(next, orderMapForRemove(props.modelValue.length, index)))
}

function move(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= props.modelValue.length) return
  const next = props.modelValue.slice()
  const [item] = next.splice(index, 1)
  next.splice(target, 0, item)
  commit(remapStepReferences(next, orderMapForMove(props.modelValue.length, index, target)))
}
</script>

<style scoped>
.step-card {
  border: 1px solid var(--color-border-2);
  border-radius: 4px;
  padding: 8px 12px;
  margin-bottom: 12px;
}

.step-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.step-order {
  flex-shrink: 0;
  font-size: 12px;
  color: var(--color-text-3);
  width: 48px;
}

.step-name {
  flex: 1;
}

.step-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  column-gap: 12px;
}
</style>
