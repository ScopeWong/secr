package ws

import "encoding/json"

// WSCmd 前端→Agent 的指令
//
// 已支持的 type：
//   - "tail"       读取/跟随日志文件
//   - "terminal"   一次性命令执行（每条命令起独立 sh -c 子进程，无会话状态）
//   - "pty"        打开一个常驻 PTY 会话（bash -i），后续输入用 pty_input 透传
//   - "pty_input"  PTY 会话的标准输入流（仅在 pty 模式下有效）
//   - "resize"     终端尺寸变更（PTY 模式下会真正调用 ioctl(TIOCSWINSZ)）
//   - "ping"       心跳
//   - "stop"       主动停止当前 handler 并关闭连接
//   - "read_file"  一次性读取指定文件的全量内容（最大 16MB）
//   - "log_upload" Agent 自助把指定日志文件上传到对象存储，返回 presigned URL
type WSCmd struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// TailPayload tail 指令参数
//
// 行数读取规则（FromLine 优先于 LastLines）：
//   - FromLine > 0：从文件第 N 行开始打印（对应 `tail -n +N`）
//   - LastLines > 0：打印末尾 N 行（对应 `tail -n N`）
//   - 二者均为 0：默认读取末尾约 4KB 内容
type TailPayload struct {
	Path      string `json:"path"`
	FromLine  int    `json:"from_line,omitempty"`  // tail -n +N
	LastLines int    `json:"last_lines,omitempty"` // tail -n N
}

// TerminalPayload terminal 指令参数（原 exec）
type TerminalPayload struct {
	Cmd  string `json:"cmd"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// PTYStartPayload pty 指令参数：开启一个常驻 PTY 会话。
//
// Shell 选择优先级：payload.Shell > 环境变量 SHELL > "bash" > "sh"。
// Cwd 为可选工作目录；为空时继承 agent 进程当前目录。
type PTYStartPayload struct {
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Shell string `json:"shell,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
}

// PTYInputPayload pty_input 指令参数：写入 PTY 主端的原始输入数据。
type PTYInputPayload struct {
	Data string `json:"data"`
}

// ResizePayload resize 指令参数
type ResizePayload struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// ReadFilePayload read_file 指令参数：一次性读取整个文件并返回。
// MaxBytes 0 表示使用默认上限 16MB；超过上限将返回 error。
type ReadFilePayload struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
}

// LogUploadPayload log_upload 指令参数：Agent 自助把节点本地日志文件上传到对象存储。
//
// 流程语义：
//  1. Agent 校验 path（绝对路径 + 禁止 ".."）；
//  2. 从 runtimeState 读取最新的 OSS 配置（来自 server 心跳下发）；
//  3. 上传文件，object key 形如 "<prefix>/<node_id>/<basename>-<unix_ts>.log"；
//  4. 生成默认 1 小时有效的 presigned GET URL，通过 log_upload_done 输出帧返回。
//
// MaxBytes 0 表示使用默认上限（256MB）；超过上限直接返回 log_upload_error。
type LogUploadPayload struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
}

// WSOutput Agent→前端 的输出
//
// 已支持的 type：
//   - "stdout"           标准输出（一次性命令 / PTY 会话共用）
//   - "stderr"           标准错误（一次性命令）
//   - "tail_data"        tail 行数据
//   - "error"            错误提示
//   - "exit"             一次性命令 / PTY 会话退出
//   - "stopped"          handler 已被主动停止
//   - "pty_ready"        PTY 会话已就绪
//   - "file_data"        read_file 返回的整个文件内容（base64）
//   - "file_eof"         read_file 完成（携带文件大小）
//   - "log_upload_done"  log_upload 成功，data 为 presigned URL，size 为字节数
//   - "log_upload_error" log_upload 失败，data 为错误描述
type WSOutput struct {
	Type     string `json:"type"`
	Data     string `json:"data,omitempty"`
	ExitCode int    `json:"exit_code,omitempty"`
	Size     int64  `json:"size,omitempty"`
}
