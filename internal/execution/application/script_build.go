package application

import "strings"

// script_build.go 批次 9：cloud_run_command 执行的 argv→shell 脚本转换。
//
// 语义对齐论证：BuildCommandArgv 已拒绝 shell 元字符 [;&|$`<>]，
// 本转换再对每个 argv 元素做 POSIX 单引号包裹（内嵌 ' 转义为 '\''），
// 此时 glob（*?）、空格、变量展开（$ 已被拒但双保险）、波浪号展开全部不可能，
// shell 执行语义与 agent 模型的 exec argv 数组等价。
// 残余差异（契约如实登记）：agent 为内核 exec 无 shell 解释器，
// COC 经 shell 执行——命令不存在时退出码为 127（shell 语义）而非 exec 失败。

// buildShellScript 把 argv 渲染为带 shebang 的单行 shell 脚本；workingDir 非空时
// 生成 cd 前缀（同样单引号包裹，路径元字符已在 ValidateCommandArguments 拒绝）。
func buildShellScript(argv []string, workingDir string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	if dir := strings.TrimSpace(workingDir); dir != "" {
		b.WriteString("cd ")
		b.WriteString(shellQuote(dir))
		b.WriteString(" && ")
	}
	for i, arg := range argv {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(shellQuote(arg))
	}
	b.WriteString("\n")
	return b.String()
}

// shellQuote POSIX 单引号包裹：单引号内除 ' 本身外一切字符字面化；
// 内嵌 ' 按 闭合-转义-重开 惯例转义为 '\”。空串渲染为 ”。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
