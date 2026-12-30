export const EN_TIMER: Record<string, string> = {
  "定时器": "Timers",
  "停止所有定时器": "Stop all timers",
  "停止全部": "Stop all",
  "停止这个定时器": "Stop this timer",
  "类型": "Type",
  "下次触发": "Next trigger",
  "创建时间": "Created",
  "任务 ID": "Job ID",
  "状态": "Status",
  "运行中": "Running",
  "开始时间": "Started",
  "已运行": "Elapsed",
  "重复": "Repeating",
  "一次性": "One-time",
  "指定时间": "Exact time",
  "已暂停": "Paused",
  "启用内置定时器": "Enable built-in timers",
  "允许 AI 创建、查看和停止会话内提醒。关闭后暂停触发和创建，已有定时器会保留。":
    "Allow AI to create, inspect, and stop reminders in a conversation. Turning this off pauses creation and delivery while preserving existing timers.",
  "优化内置提示词": "Optimize built-in prompt",
  "启用内置提示词的优化版本。关闭后回到原始内置提示词；中途切换会导致当前会话的前缀缓存失效。":
    "Use the optimized built-in prompt. Turning it off restores the original prompt; switching mid-session invalidates the current session's prefix cache.",
  "发送会话时顺带发送时间": "Send message times",
  "启用内置浏览器": "Enable built-in browser",
  "使用软件内置的固定版本 Chromium，允许 AI 打开、读取、操作和调试网页。关闭后浏览器工具不会发送给模型。":
    "Use the fixed-version Chromium bundled with the app so AI can open, read, operate, and debug web pages. When off, browser tools are not sent to the model.",
  "允许无效 HTTPS 证书": "Allow invalid HTTPS certificates",
  "授权 AI 仅在新建隔离浏览器会话时忽略自签名或无效证书。默认仍校验证书，不影响系统浏览器。":
    "Authorize AI to ignore self-signed or invalid certificates only in a newly isolated browser context. Certificates are still verified by default and the system browser is unaffected.",
  "启用 view_video 工具": "Enable view_video",
  "允许 AI 从本地视频按时间抽帧，拼成带时间戳的图片进行分析。仅分析画面，支持当前客户端可解码的视频。": "Let AI inspect timestamped frames from local videos. Visuals only. Supports videos this client can decode.",
  "启用 merge_images 工具": "Enable merge_images",
  "允许 AI 将多张本地图片按顺序拼成带编号的网格，便于对比和分析。": "Let AI compare local images in numbered grids, in the order provided.",
  "启用 show_file 工具": "Enable show_file",
  "允许 AI 展示单个文件或文件列表，手机可查看详情并下载。需要展示图片内容时，请使用 show_image。": "Let AI share one or more files for viewing details and downloading on mobile. Use show_image to display image content.",
  "防止思考空转": "Prevent reasoning loops",
  "启用流式重复检测：当模型反复输出相同内容时中断本轮思考。关闭后保持原有行为。":
    "Turn on streaming repetition detection so a turn stops thinking when the model keeps repeating itself. When off, the previous behaviour is kept.",
  "打开后，每条你发送的消息会附带发送时间一并交给模型，并在会话中你的名字旁显示。中途切换会导致当前会话的前缀缓存失效。":
    "Attach the send time to every message you send for the model, and show the clock next to your name in the transcript. Switching mid-session invalidates the current session's prefix cache.",
};
