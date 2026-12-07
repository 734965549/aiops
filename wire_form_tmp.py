p = r"web/src/views/notifications/components/ChannelsPanel.vue"
src = open(p, encoding="utf-8").read()

# 1. form reactive gains secret_ref
old = "const form = reactive({ name: '', channel_type: 'webhook', endpoint: '', timeout_seconds: 10, description: '' })"
new = "const form = reactive({ name: '', channel_type: 'webhook', endpoint: '', secret_ref: '', timeout_seconds: 10, description: '' })"
assert src.count(old) == 1
src = src.replace(old, new)

# 2. type select options: add the missing 4 types
old = """            <a-option value="webhook">通用 Webhook</a-option>
            <a-option value="wecom_bot">企业微信机器人</a-option>
          </a-select>"""
if src.count(old) != 1:
    # fallback: locate by the wecom option only
    anchor = '<a-option value="wecom_bot">'
    i = src.find(anchor)
    end = src.find("</a-option>", i) + len("</a-option>")
    insert_at = end
    addition = (
        '\n            <a-option value="dingtalk">钉钉机器人</a-option>'
        '\n            <a-option value="feishu">飞书机器人</a-option>'
        '\n            <a-option value="slack">Slack</a-option>'
        '\n            <a-option value="email">邮件</a-option>'
    )
    src = src[:insert_at] + addition + src[insert_at:]
    print("options added (fallback path)")
else:
    new = """            <a-option value="webhook">通用 Webhook</a-option>
            <a-option value="wecom_bot">企业微信机器人</a-option>
            <a-option value="dingtalk">钉钉机器人</a-option>
            <a-option value="feishu">飞书机器人</a-option>
            <a-option value="slack">Slack</a-option>
            <a-option value="email">邮件</a-option>
          </a-select>"""
    src = src.replace(old, new)
    print("options added")

# 3. secret_ref form item after endpoint item (only for dingtalk/feishu)
anchor = '<a-input v-model="form.endpoint"'
i = src.find(anchor)
assert i > 0
# end of that form-item: find closing </a-form-item> after it
end = src.find("</a-form-item>", i) + len("</a-form-item>")
addition = (
    '\n        <a-form-item'
    '\n          v-if="form.channel_type === \'dingtalk\' || form.channel_type === \'feishu\'"'
    '\n          label="加签密钥（机器人未开启加签可留空）"'
    '\n        >'
    '\n          <a-input'
    '\n            v-model="form.secret_ref"'
    '\n            placeholder="开启加签时填写密钥本体；凭据级敏感，提交后不回显"'
    '\n          />'
    '\n        </a-form-item>'
)
src = src[:end] + addition + src[end:]
print("secret_ref field added")

# 4. payload includes secret_ref on create + update (when non-empty)
old = """      await updateChannel(editing.value.channel_id, {
        name: form.name, endpoint: form.endpoint, timeout_seconds: form.timeout_seconds, description: form.description,
      })"""
new = """      await updateChannel(editing.value.channel_id, {
        name: form.name, endpoint: form.endpoint, secret_ref: form.secret_ref || undefined,
        timeout_seconds: form.timeout_seconds, description: form.description,
      })"""
assert src.count(old) == 1, "update anchor"
src = src.replace(old, new)
old = """      await createChannel({
        name: form.name, channel_type: form.channel_type, endpoint: form.endpoint,
        timeout_seconds: form.timeout_seconds, description: form.description,
      })"""
new = """      await createChannel({
        name: form.name, channel_type: form.channel_type, endpoint: form.endpoint,
        secret_ref: form.secret_ref || undefined,
        timeout_seconds: form.timeout_seconds, description: form.description,
      })"""
assert src.count(old) == 1, "create anchor"
src = src.replace(old, new)
open(p, "w", encoding="utf-8", newline="").write(src)
print("payload wired")
