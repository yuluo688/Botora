package i18n

import (
	"fmt"
	"regexp"
	"strings"
)

type patternRule struct {
	re *regexp.Regexp
	fn func(loc Locale, m []string) string
}

func fmtPattern(re *regexp.Regexp, templates map[Locale]string) patternRule {
	return patternRule{
		re: re,
		fn: func(loc Locale, m []string) string {
			tpl, ok := templates[loc]
			if !ok {
				return m[0]
			}
			args := make([]any, len(m)-1)
			for i := 1; i < len(m); i++ {
				args[i-1] = m[i]
			}
			return fmt.Sprintf(tpl, args...)
		},
	}
}

var patternRules []patternRule

func init() {
	patternRules = []patternRule{
		// Wait heartbeat & tool progress
		{
			re: regexp.MustCompile(`^(.+)（本步骤已耗时 (\d+) 秒）…$`),
			fn: func(loc Locale, m []string) string {
				label := Localize(loc, m[1])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("%s（本步驟已耗時 %s 秒）…", label, m[2])
				case En:
					return fmt.Sprintf("%s (%s s elapsed)…", label, m[2])
				case Ja:
					return fmt.Sprintf("%s（このステップの経過時間: %s 秒）…", label, m[2])
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^(.+)失败。(.+)$`),
			fn: func(loc Locale, m []string) string {
				action := Localize(loc, m[1])
				reason := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return action + "失敗。" + reason
				case En:
					return action + " failed: " + reason
				case Ja:
					return action + "に失敗しました。" + reason
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^正在(.+)$`),
			fn: func(loc Locale, m []string) string {
				rest := Localize(loc, m[1])
				switch loc {
				case ZhTW:
					return "正在" + rest
				case En:
					if rest == m[1] {
						return "Running: " + rest
					}
					return rest
				case Ja:
					if rest == m[1] {
						return rest + "を実行中"
					}
					return rest + "中"
				default:
					return m[0]
				}
			},
		},
		fmtPattern(regexp.MustCompile(`^调用 MCP 工具「(.+)」$`), map[Locale]string{
			ZhTW: "呼叫 MCP 工具「%s」",
			En:   "Calling MCP tool \"%s\"",
			Ja:   "MCP ツール「%s」を呼び出し",
		}),
		fmtPattern(regexp.MustCompile(`^调用工具「(.+)」$`), map[Locale]string{
			ZhTW: "呼叫工具「%s」",
			En:   "Calling tool \"%s\"",
			Ja:   "ツール「%s」を呼び出し",
		}),
		fmtPattern(regexp.MustCompile(`^调用 MCP 工具 · (.+) / (.+)$`), map[Locale]string{
			ZhTW: "呼叫 MCP 工具 · %s / %s",
			En:   "Call MCP tool · %s / %s",
			Ja:   "MCP ツール呼び出し · %s / %s",
		}),
		{
			re: regexp.MustCompile(`^(.+)（限时 ([^）]+) 秒）$`),
			fn: func(loc Locale, m []string) string {
				stage := Localize(loc, m[1])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("%s（限時 %s 秒）", stage, m[2])
				case En:
					return fmt.Sprintf("%s (timeout %s s)", stage, m[2])
				case Ja:
					return fmt.Sprintf("%s（制限時間 %s 秒）", stage, m[2])
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^(.+)（HTTP (\d+)）。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[1])
				next := Localize(loc, m[3])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("%s（HTTP %s）。%s", reason, m[2], next)
				case En:
					return fmt.Sprintf("%s (HTTP %s). %s", reason, m[2], next)
				case Ja:
					return fmt.Sprintf("%s（HTTP %s）。%s", reason, m[2], next)
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^(.+)（HTTP (\d+)）$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[1])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("%s（HTTP %s）", reason, m[2])
				case En:
					return fmt.Sprintf("%s (HTTP %s)", reason, m[2])
				case Ja:
					return fmt.Sprintf("%s（HTTP %s）", reason, m[2])
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^提供商 ([^：]+)：(.+)$`),
			fn: func(loc Locale, m []string) string {
				detail := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("提供商 %s：%s", m[1], detail)
				case En:
					return fmt.Sprintf("Provider %s: %s", m[1], detail)
				case Ja:
					return fmt.Sprintf("プロバイダー %s：%s", m[1], detail)
				default:
					return m[0]
				}
			},
		},
		// Passwords & HTTP limits
		fmtPattern(regexp.MustCompile(`^密码至少需要 (\d+) 位$`), map[Locale]string{
			ZhTW: "密碼至少需要 %s 位",
			En:   "Password must be at least %s characters",
			Ja:   "パスワードは %s 文字以上である必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^密码不能超过 (\d+) 字节$`), map[Locale]string{
			ZhTW: "密碼不能超過 %s 位元組",
			En:   "Password cannot exceed %s bytes",
			Ja:   "パスワードは %s バイト以内にしてください",
		}),
		fmtPattern(regexp.MustCompile(`^消息体不能超过 (.+)$`), map[Locale]string{
			ZhTW: "訊息主體不能超過 %s",
			En:   "Message payload cannot exceed %s",
			Ja:   "メッセージ本文は %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^群聊消息体不能超过 (.+)$`), map[Locale]string{
			ZhTW: "群聊訊息主體不能超過 %s",
			En:   "Group message payload cannot exceed %s",
			Ja:   "グループメッセージ本文は %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^单个附件不能超过 (.+)$`), map[Locale]string{
			ZhTW: "單個附件不能超過 %s",
			En:   "A single attachment cannot exceed %s",
			Ja:   "1つの添付ファイルは %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^单个文件附件不能超过 (.+)$`), map[Locale]string{
			ZhTW: "單個檔案附件不能超過 %s",
			En:   "A single file attachment cannot exceed %s",
			Ja:   "1つのファイル添付は %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^单张图片不能超过 (.+)$`), map[Locale]string{
			ZhTW: "單張圖片不能超過 %s",
			En:   "A single image cannot exceed %s",
			Ja:   "1枚の画像は %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^单条消息附件与图片合计不能超过 (.+)$`), map[Locale]string{
			ZhTW: "單則訊息附件與圖片合計不能超過 %s",
			En:   "Combined attachments and images in a single message cannot exceed %s",
			Ja:   "1件のメッセージ内の添付ファイルと画像の合計は %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^请输入有效消息、请求编号及最多 (\d+) 张图片与 (\d+) 个附件$`), map[Locale]string{
			ZhTW: "請輸入有效訊息、請求編號及最多 %s 張圖片與 %s 個附件",
			En:   "Enter a valid message, request ID, and at most %s images and %s attachments",
			Ja:   "有効なメッセージ、リクエストID、および最大 %s 枚の画像・%s 個の添付ファイルを入力してください",
		}),
		fmtPattern(regexp.MustCompile(`^请输入有效群聊消息、请求编号及最多 (\d+) 张图片与 (\d+) 个附件$`), map[Locale]string{
			ZhTW: "請輸入有效群聊訊息、請求編號及最多 %s 張圖片與 %s 個附件",
			En:   "Enter a valid group message, request ID, and at most %s images and %s attachments",
			Ja:   "有効なグループメッセージ、リクエストID、および最大 %s 枚の画像・%s 個の添付ファイルを入力してください",
		}),
		fmtPattern(regexp.MustCompile(`^无法查看：仅支持不超过 (.+) 的 UTF-8 \.txt 或 \.md 文件$`), map[Locale]string{
			ZhTW: "無法檢視：僅支援不超過 %s 的 UTF-8 .txt 或 .md 檔案",
			En:   "Cannot preview: only UTF-8 .txt or .md files up to %s are supported",
			Ja:   "表示できません：%s 以下の UTF-8 .txt または .md ファイルのみ対応しています",
		}),
		fmtPattern(regexp.MustCompile(`^编辑请求体超过 (.+) 限制$`), map[Locale]string{
			ZhTW: "編輯請求主體超過 %s 限制",
			En:   "Edit request body exceeds %s limit",
			Ja:   "編集リクエストが %s の上限を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^文本内容超过 (.+) 限制$`), map[Locale]string{
			ZhTW: "文字內容超過 %s 限制",
			En:   "Text content exceeds %s limit",
			Ja:   "テキスト内容が %s の上限を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^无法保存副本；请检查文件、名称和 (.+) 限制$`), map[Locale]string{
			ZhTW: "無法儲存副本；請檢查檔案、名稱和 %s 限制",
			En:   "Cannot save copy; check file, name, and %s limit",
			Ja:   "コピーを保存できません。ファイル、名前、および %s の上限を確認してください",
		}),
		fmtPattern(regexp.MustCompile(`^请求体超过 (.+)$`), map[Locale]string{
			ZhTW: "請求主體超過 %s",
			En:   "Request body exceeds %s",
			Ja:   "リクエストボディが %s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^文件超过 (.+)$`), map[Locale]string{
			ZhTW: "檔案超過 %s",
			En:   "File exceeds %s",
			Ja:   "ファイルが %s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^工作区文件超过 (.+) 限制$`), map[Locale]string{
			ZhTW: "工作區檔案超過 %s 限制",
			En:   "Workspace file exceeds %s limit",
			Ja:   "ワークスペースファイルが %s の上限を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^文件不可用、已变化或超过 (.+)$`), map[Locale]string{
			ZhTW: "檔案不可用、已變更或超過 %s",
			En:   "File is unavailable, modified, or exceeds %s",
			Ja:   "ファイルが利用できないか、変更されたか、%s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^文件内容须为非空 UTF-8 文本，最多 (.+)$`), map[Locale]string{
			ZhTW: "檔案內容須為非空 UTF-8 文字，最多 %s",
			En:   "File content must be non-empty UTF-8 text up to %s",
			Ja:   "ファイル内容は空でない UTF-8 テキスト（最大 %s）である必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^每轮最多附 (\d+) 个文件$`), map[Locale]string{
			ZhTW: "每輪最多附帶 %s 個檔案",
			En:   "At most %s files can be attached per turn",
			Ja:   "1ターンあたり最大 %s 個までファイルを添付できます",
		}),
		fmtPattern(regexp.MustCompile(`^本轮文件附件总大小不能超过 (.+)$`), map[Locale]string{
			ZhTW: "本輪檔案附件總大小不能超過 %s",
			En:   "Total attachment size for this turn cannot exceed %s",
			Ja:   "このターンの添付ファイル合計サイズは %s を超えられません",
		}),
		fmtPattern(regexp.MustCompile(`^容量限制 (.+) 必须大于 0$`), map[Locale]string{
			ZhTW: "容量限制 %s 必須大於 0",
			En:   "Capacity limit %s must be greater than 0",
			Ja:   "容量制限 %s は 0 より大きい必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^SKILL\.md 超过 (.+) 上限$`), map[Locale]string{
			ZhTW: "SKILL.md 超過 %s 上限",
			En:   "SKILL.md exceeds %s limit",
			Ja:   "SKILL.md が %s の上限を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^Skill 正文过长（上限 (.+)）或包含非法字符$`), map[Locale]string{
			ZhTW: "Skill 正文過長（上限 %s）或包含非法字元",
			En:   "Skill content is too long (limit %s) or contains invalid characters",
			Ja:   "Skill 本文が長すぎる（上限 %s）か、無効な文字が含まれています",
		}),
		fmtPattern(regexp.MustCompile(`^SKILL\.md 草稿须为 (.+) 以内的 UTF-8 文本$`), map[Locale]string{
			ZhTW: "SKILL.md 草稿須為 %s 以內的 UTF-8 文字",
			En:   "SKILL.md draft must be UTF-8 text up to %s",
			Ja:   "SKILL.md ドラフトは %s 以内の UTF-8 テキストである必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^SKILL\.md 必须是 UTF-8 文本且不超过 (.+)$`), map[Locale]string{
			ZhTW: "SKILL.md 必須是 UTF-8 文字且不超過 %s",
			En:   "SKILL.md must be UTF-8 text up to %s",
			Ja:   "SKILL.md は %s 以下の UTF-8 テキストである必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^生成的 SKILL\.md 超过 (.+)$`), map[Locale]string{
			ZhTW: "產生的 SKILL.md 超過 %s",
			En:   "Generated SKILL.md exceeds %s",
			Ja:   "生成された SKILL.md が %s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^无法读完 SKILL\.md，文件须不超过 (.+)$`), map[Locale]string{
			ZhTW: "無法讀完 SKILL.md，檔案須不超過 %s",
			En:   "Failed to finish reading SKILL.md; file must not exceed %s",
			Ja:   "SKILL.md を読み切れませんでした。ファイルは %s 以下である必要があります",
		}),
		fmtPattern(regexp.MustCompile(`^下载文件不存在、不是普通文件或超过 (.+)$`), map[Locale]string{
			ZhTW: "下載檔案不存在、不是普通檔案或超過 %s",
			En:   "Downloaded file does not exist, is not a regular file, or exceeds %s",
			Ja:   "ダウンロードファイルが存在しないか、通常ファイルではないか、%s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^读取下载文件失败或超过 (.+)$`), map[Locale]string{
			ZhTW: "讀取下載檔案失敗或超過 %s",
			En:   "Failed to read downloaded file or it exceeds %s",
			Ja:   "ダウンロードファイルの読み取りに失敗したか、%s を超えています",
		}),
		fmtPattern(regexp.MustCompile(`^录屏文件超过 (.+) 上限，请缩短录制时长$`), map[Locale]string{
			ZhTW: "錄影檔案超過 %s 上限，請縮短錄製時長",
			En:   "Screen recording exceeds %s limit; shorten recording duration",
			Ja:   "画面録画ファイルが %s の上限を超えています。録画時間を短くしてください",
		}),
		// ChatGPT OAuth & HTTP failure patterns
		fmtPattern(regexp.MustCompile(`^当前 ChatGPT 账号或工作区暂不符合订阅额度共享条件（([^）]+)）。请前往应用设置检查订阅状态或切换账号。$`), map[Locale]string{
			ZhTW: "目前 ChatGPT 帳號或工作區暫不符合訂閱額度共享條件（%s）。請前往應用設定檢查訂閱狀態或切換帳號。",
			En:   "This ChatGPT account or workspace is not eligible for plan usage (%s). Check subscription status in Application Settings or switch accounts.",
			Ja:   "現在の ChatGPT アカウントまたはワークスペースはサブスクリプション利用枠の対象外です（%s）。アプリ設定で状態を確認するかアカウントを切り替えてください。",
		}),
		fmtPattern(regexp.MustCompile(`^当前 ChatGPT 账号或工作区暂不符合订阅额度共享条件（([^）]+)）。$`), map[Locale]string{
			ZhTW: "目前 ChatGPT 帳號或工作區暫不符合訂閱額度共享條件（%s）。",
			En:   "This ChatGPT account or workspace is not eligible for plan usage (%s).",
			Ja:   "現在の ChatGPT アカウントまたはワークスペースはサブスクリプション利用枠の対象外です（%s）。",
		}),
		fmtPattern(regexp.MustCompile(`^当前模型或请求参数不受 ChatGPT 订阅调用支持（([^）]+)），请切换受支持的模型或调整请求后再试。$`), map[Locale]string{
			ZhTW: "目前模型或請求參數不受 ChatGPT 訂閱呼叫支援（%s），請切換受支援的模型或調整請求後再試。",
			En:   "The selected model or request parameters are not supported on the ChatGPT plan (%s). Switch to a supported model or adjust your request.",
			Ja:   "現在のモデルまたはリクエストパラメータは ChatGPT プランではサポートされていません（%s）。対応モデルに切り替えるか設定を調整して再試行してください。",
		}),
		fmtPattern(regexp.MustCompile(`^ChatGPT 订阅授权上下文无效或缺少权限（([^）]+)）。请在应用设置 → 模型设置中重新登录授权。$`), map[Locale]string{
			ZhTW: "ChatGPT 訂閱授權上下文無效或缺少權限（%s）。請在應用設定 → 模型設定中重新登入授權。",
			En:   "ChatGPT plan authorization context is invalid or missing permission (%s). Sign in again under Settings -> Models.",
			Ja:   "ChatGPT プランの認証コンテキストが無効または権限不足です（%s）。アプリ設定 → モデル設定から再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^ChatGPT 授权已失效（([^）]+)），请重新登录授权$`), map[Locale]string{
			ZhTW: "ChatGPT 授權已失效（%s），請重新登入授權",
			En:   "ChatGPT authorization expired or was revoked (%s). Please sign in again.",
			Ja:   "ChatGPT の認証が無効になりました（%s）。再ログインしてください",
		}),
		fmtPattern(regexp.MustCompile(`^该 ChatGPT 账号正被模型提供商“(.+)”绑定使用，请先解除绑定或删除对应提供商后再移除账号。$`), map[Locale]string{
			ZhTW: "該 ChatGPT 帳號正被模型提供商「%s」綁定使用，請先解除綁定或刪除對應提供商後再移除帳號。",
			En:   "This ChatGPT account is used by provider \"%s\". Unbind or remove that provider first.",
			Ja:   "この ChatGPT アカウントはモデルプロバイダー「%s」に紐付けられています。先に紐付けを解除またはプロバイダーを削除してください。",
		}),
		fmtPattern(regexp.MustCompile(`^OpenAI 令牌接口返回 HTTP (\d+)（([^）]+)）$`), map[Locale]string{
			ZhTW: "OpenAI 權杖介面傳回 HTTP %s（%s）",
			En:   "OpenAI token endpoint returned HTTP %s (%s)",
			Ja:   "OpenAI トークンエンドポイントが HTTP %s（%s）を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI OIDC 配置失败（HTTP (\d+)）$`), map[Locale]string{
			ZhTW: "取得 OpenAI OIDC 設定失敗（HTTP %s）",
			En:   "Failed to fetch OpenAI OIDC configuration (HTTP %s)",
			Ja:   "OpenAI OIDC 設定の取得に失敗しました（HTTP %s）",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI JWKS 公钥失败（HTTP (\d+)）$`), map[Locale]string{
			ZhTW: "取得 OpenAI JWKS 公鑰失敗（HTTP %s）",
			En:   "Failed to fetch OpenAI JWKS keys (HTTP %s)",
			Ja:   "OpenAI JWKS 公開鍵の取得に失敗しました（HTTP %s）",
		}),
		fmtPattern(regexp.MustCompile(`^OIDC issuer 不匹配: (.+)$`), map[Locale]string{
			ZhTW: "OIDC issuer 不符：%s",
			En:   "OIDC issuer mismatch: %s",
			Ja:   "OIDC issuer が一致しません: %s",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI OIDC 配置失败：OpenAI 服务返回 HTTP (\d+)，请稍后重试。$`), map[Locale]string{
			ZhTW: "取得 OpenAI OIDC 設定失敗：OpenAI 服務傳回 HTTP %s，請稍後重試。",
			En:   "Failed to fetch OpenAI OIDC configuration: OpenAI returned HTTP %s; try again shortly.",
			Ja:   "OpenAI OIDC 設定の取得に失敗しました：OpenAI サービスが HTTP %s を返しました。しばらくしてから再試行してください。",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI OIDC 配置被拒绝（HTTP (\d+)），请前往应用设置 → 模型设置重新登录授权。$`), map[Locale]string{
			ZhTW: "取得 OpenAI OIDC 設定遭拒（HTTP %s），請前往應用設定 → 模型設定重新登入授權。",
			En:   "OpenAI OIDC configuration request was denied (HTTP %s). Sign in again under Settings -> Models.",
			Ja:   "OpenAI OIDC 設定の取得が拒否されました（HTTP %s）。アプリ設定 → モデル設定から再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI OIDC 配置失败（HTTP (\d+)），请稍后重试或重新登录授权。$`), map[Locale]string{
			ZhTW: "取得 OpenAI OIDC 設定失敗（HTTP %s），請稍後重試或重新登入授權。",
			En:   "Failed to fetch OpenAI OIDC configuration (HTTP %s); retry shortly or sign in again.",
			Ja:   "OpenAI OIDC 設定の取得に失敗しました（HTTP %s）。しばらくしてから再試行するか再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI 公钥失败：OpenAI 服务返回 HTTP (\d+)，请稍后重试。$`), map[Locale]string{
			ZhTW: "取得 OpenAI 公鑰失敗：OpenAI 服務傳回 HTTP %s，請稍後重試。",
			En:   "Failed to fetch OpenAI public keys: OpenAI returned HTTP %s; try again shortly.",
			Ja:   "OpenAI 公開鍵の取得に失敗しました：OpenAI サービスが HTTP %s を返しました。しばらくしてから再試行してください。",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI 公钥被拒绝（HTTP (\d+)），请前往应用设置 → 模型设置重新登录授权。$`), map[Locale]string{
			ZhTW: "取得 OpenAI 公鑰遭拒（HTTP %s），請前往應用設定 → 模型設定重新登入授權。",
			En:   "OpenAI public key request was denied (HTTP %s). Sign in again under Settings -> Models.",
			Ja:   "OpenAI 公開鍵の取得が拒否されました（HTTP %s）。アプリ設定 → モデル設定から再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^获取 OpenAI 公钥失败（HTTP (\d+)），请稍后重试或重新登录授权。$`), map[Locale]string{
			ZhTW: "取得 OpenAI 公鑰失敗（HTTP %s），請稍後重試或重新登入授權。",
			En:   "Failed to fetch OpenAI public keys (HTTP %s); retry shortly or sign in again.",
			Ja:   "OpenAI 公開鍵の取得に失敗しました（HTTP %s）。しばらくしてから再試行するか再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^刷新 ChatGPT 访问令牌失败：OpenAI 服务返回 HTTP (\d+)，请稍后重试。$`), map[Locale]string{
			ZhTW: "重新整理 ChatGPT 存取權杖失敗：OpenAI 服務傳回 HTTP %s，請稍後重試。",
			En:   "Failed to refresh ChatGPT access token: OpenAI returned HTTP %s; try again shortly.",
			Ja:   "ChatGPT アクセストークンの更新に失敗しました：OpenAI サービスが HTTP %s を返しました。しばらくしてから再試行してください。",
		}),
		fmtPattern(regexp.MustCompile(`^刷新 ChatGPT 访问令牌被拒绝（HTTP (\d+)），请前往应用设置 → 模型设置重新登录授权。$`), map[Locale]string{
			ZhTW: "重新整理 ChatGPT 存取權杖遭拒（HTTP %s），請前往應用設定 → 模型設定重新登入授權。",
			En:   "ChatGPT access token refresh was denied (HTTP %s). Sign in again under Settings -> Models.",
			Ja:   "ChatGPT アクセストークンの更新が拒否されました（HTTP %s）。アプリ設定 → モデル設定から再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^刷新 ChatGPT 访问令牌失败（HTTP (\d+)），请稍后重试或重新登录授权。$`), map[Locale]string{
			ZhTW: "重新整理 ChatGPT 存取權杖失敗（HTTP %s），請稍後重試或重新登入授權。",
			En:   "Failed to refresh ChatGPT access token (HTTP %s); retry shortly or sign in again.",
			Ja:   "ChatGPT アクセストークンの更新に失敗しました（HTTP %s）。しばらくしてから再試行するか再認証してください。",
		}),
		fmtPattern(regexp.MustCompile(`^撤销令牌接口返回 HTTP (\d+)$`), map[Locale]string{
			ZhTW: "撤銷權杖介面傳回 HTTP %s",
			En:   "Token revocation endpoint returned HTTP %s",
			Ja:   "トークン取り消しエンドポイントが HTTP %s を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^TURN 凭据服务返回 HTTP (\d+)$`), map[Locale]string{
			ZhTW: "TURN 憑證服務傳回 HTTP %s",
			En:   "TURN credential service returned HTTP %s",
			Ja:   "TURN 資格情報サービスが HTTP %s を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^下载 SKILL\.md 返回 HTTP (\d+)，请使用直接返回文件内容的链接$`), map[Locale]string{
			ZhTW: "下載 SKILL.md 傳回 HTTP %s，請使用直接傳回檔案內容的連結",
			En:   "Downloading SKILL.md returned HTTP %s; provide a direct raw file URL",
			Ja:   "SKILL.md のダウンロードが HTTP %s を返しました。ファイル内容を直接返す URL を指定してください",
		}),
		fmtPattern(regexp.MustCompile(`^下载更新包返回 HTTP (\d+)$`), map[Locale]string{
			ZhTW: "下載更新包傳回 HTTP %s",
			En:   "Update download returned HTTP %s",
			Ja:   "アップデートパッケージのダウンロードが HTTP %s を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^(.+) API 返回 HTTP (\d+)$`), map[Locale]string{
			ZhTW: "%s API 傳回 HTTP %s",
			En:   "%s API returned HTTP %s",
			Ja:   "%s API が HTTP %s を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^浏览器打开网页时收到 HTTP (\d+)$`), map[Locale]string{
			ZhTW: "瀏覽器開啟網頁時收到 HTTP %s",
			En:   "Browser received HTTP %s while opening the page",
			Ja:   "ブラウザでページを開いた際に HTTP %s を受信しました",
		}),
		fmtPattern(regexp.MustCompile(`^浏览器执行操作失败（CDP (-?\d+)：(.+)）$`), map[Locale]string{
			ZhTW: "瀏覽器執行操作失敗（CDP %s：%s）",
			En:   "Browser operation failed (CDP %s: %s)",
			Ja:   "ブラウザ操作に失敗しました（CDP %s：%s）",
		}),
		fmtPattern(regexp.MustCompile(`^浏览器执行操作失败（CDP 错误码 (-?\d+)）$`), map[Locale]string{
			ZhTW: "瀏覽器執行操作失敗（CDP 錯誤碼 %s）",
			En:   "Browser operation failed (CDP code %s)",
			Ja:   "ブラウザ操作に失敗しました（CDP エラーコード %s）",
		}),
		fmtPattern(regexp.MustCompile(`^外部命令执行失败（退出码 (-?\d+)）$`), map[Locale]string{
			ZhTW: "外部命令執行失敗（結束碼 %s）",
			En:   "External command failed (exit code %s)",
			Ja:   "外部コマンドが失敗しました（終了コード %s）",
		}),
		fmtPattern(regexp.MustCompile(`^网络通信失败（(.+)）$`), map[Locale]string{
			ZhTW: "網路通訊失敗（%s）",
			En:   "Network communication failed (%s)",
			Ja:   "ネットワーク通信に失敗しました（%s）",
		}),
		fmtPattern(regexp.MustCompile(`^系统操作失败（错误码 (-?\d+)）$`), map[Locale]string{
			ZhTW: "系統操作失敗（錯誤碼 %s）",
			En:   "System operation failed (error code %s)",
			Ja:   "システム操作に失敗しました（エラーコード %s）",
		}),
		fmtPattern(regexp.MustCompile(`^MCP 服务进程异常退出（退出码 (-?\d+)）$`), map[Locale]string{
			ZhTW: "MCP 服務處理程序異常結束（結束碼 %s）",
			En:   "MCP server process exited unexpectedly (exit code %s)",
			Ja:   "MCP サーバープロセスが異常終了しました（終了コード %s）",
		}),
		{
			re: regexp.MustCompile(`^MCP 工具「(.+)」调用失败。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("MCP 工具「%s」呼叫失敗。%s", m[1], reason)
				case En:
					return fmt.Sprintf("MCP tool \"%s\" failed. %s", m[1], reason)
				case Ja:
					return fmt.Sprintf("MCP ツール「%s」の呼び出しに失敗しました。%s", m[1], reason)
				default:
					return m[0]
				}
			},
		},
		fmtPattern(regexp.MustCompile(`^MCP 工具「(.+)」返回了错误结果$`), map[Locale]string{
			ZhTW: "MCP 工具「%s」傳回了錯誤結果",
			En:   "MCP tool \"%s\" returned an error result",
			Ja:   "MCP ツール「%s」がエラー結果を返しました",
		}),
		fmtPattern(regexp.MustCompile(`^接管名额已被 (.+) 占用$`), map[Locale]string{
			ZhTW: "接管名額已被 %s 佔用",
			En:   "Control slot is currently in use by %s",
			Ja:   "操作権限は現在 %s によって使用中です",
		}),
		// Dynamic tasks, collab, confirmation & tool steps
		fmtPattern(regexp.MustCompile(`^正在与「(.+)」对话协作$`), map[Locale]string{
			ZhTW: "正在與「%s」對話協作",
			En:   "Collaborating with \"%s\"",
			Ja:   "「%s」と連携して会話中",
		}),
		fmtPattern(regexp.MustCompile(`^已收到「(.+)」的协作回复$`), map[Locale]string{
			ZhTW: "已收到「%s」的協作回覆",
			En:   "Received reply from \"%s\"",
			Ja:   "「%s」から連携返信を受信しました",
		}),
		fmtPattern(regexp.MustCompile(`^正在并行向 (\d+) 个协作成员提问$`), map[Locale]string{
			ZhTW: "正在並行向 %s 個協作成員提問",
			En:   "Consulting %s collaborator Bots in parallel",
			Ja:   "%s 体の連携 Bot に並行して問い合わせ中",
		}),
		fmtPattern(regexp.MustCompile(`^已汇总 (\d+) 个协作成员答复$`), map[Locale]string{
			ZhTW: "已彙總 %s 個協作成員答覆",
			En:   "Collected replies from %s collaborator Bots",
			Ja:   "%s 体の連携 Bot からの回答を集約しました",
		}),
		fmtPattern(regexp.MustCompile(`^单次并行协作最多支持 (\d+) 个目标 Bot$`), map[Locale]string{
			ZhTW: "單次並行協作最多支援 %s 個目標 Bot",
			En:   "Parallel collaboration supports at most %s target Bots",
			Ja:   "1回の並行連携では最大 %s 体の Bot まで指定できます",
		}),
		fmtPattern(regexp.MustCompile(`^来自 Bot「(.+)」的委派任务\n([\s\S]+)$`), map[Locale]string{
			ZhTW: "來自 Bot「%s」的委派任務\n%s",
			En:   "Delegated task from Bot \"%s\"\n%s",
			Ja:   "Bot「%s」からの委任タスク\n%s",
		}),
		{
			re: regexp.MustCompile(`^定时任务第 (\d+) 次执行失败，将在 (\d+) 秒后重试。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[3])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("定時任務第 %s 次執行失敗，將在 %s 秒後重試。%s", m[1], m[2], reason)
				case En:
					return fmt.Sprintf("Routine attempt #%s failed; retrying in %s s. %s", m[1], m[2], reason)
				case Ja:
					return fmt.Sprintf("定期タスクの %s 回目の実行に失敗しました。%s 秒後に再試行します。%s", m[1], m[2], reason)
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^定时任务「(.+)」未完成。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("定時任務「%s」未完成。%s", m[1], reason)
				case En:
					return fmt.Sprintf("Routine \"%s\" did not finish. %s", m[1], reason)
				case Ja:
					return fmt.Sprintf("定期タスク「%s」は完了しませんでした。%s", m[1], reason)
				default:
					return m[0]
				}
			},
		},
		fmtPattern(regexp.MustCompile(`^已安装 MCP · (.+)（(\d+) 个工具）$`), map[Locale]string{
			ZhTW: "已安裝 MCP · %s（%s 個工具）",
			En:   "Installed MCP · %s (%s tools)",
			Ja:   "MCP をインストール済み · %s（%s 個のツール）",
		}),
		fmtPattern(regexp.MustCompile(`^已连接 MCP · (.+)（(\d+) 个工具）$`), map[Locale]string{
			ZhTW: "已連線 MCP · %s（%s 個工具）",
			En:   "Connected MCP · %s (%s tools)",
			Ja:   "MCP に接続済み · %s（%s 個のツール）",
		}),
		fmtPattern(regexp.MustCompile(`^已加载 (\d+) 个 Skill 技能$`), map[Locale]string{
			ZhTW: "已載入 %s 個 Skill 技能",
			En:   "Loaded %s skills",
			Ja:   "%s 個の Skill を読み込みました",
		}),
		fmtPattern(regexp.MustCompile(`^已查看当前 Bot 定时任务列表（(\d+) 条）$`), map[Locale]string{
			ZhTW: "已檢視目前 Bot 定時任務列表（%s 筆）",
			En:   "Listed Bot routines (%s items)",
			Ja:   "Bot の定期タスク一覧を取得しました（%s 件）",
		}),
		fmtPattern(regexp.MustCompile(`^已获取桌面窗口列表（(\d+) 个）$`), map[Locale]string{
			ZhTW: "已取得桌面視窗列表（%s 個）",
			En:   "Listed desktop windows (%s)",
			Ja:   "デスクトップウィンドウ一覧を取得しました（%s 件）",
		}),
		fmtPattern(regexp.MustCompile(`^已获取系统进程列表（(\d+) 个）$`), map[Locale]string{
			ZhTW: "已取得系統處理程序列表（%s 個）",
			En:   "Listed host processes (%s)",
			Ja:   "ホストプロセス一覧を取得しました（%s 件）",
		}),
		fmtPattern(regexp.MustCompile(`^已结束 (\d+) 个宿主机进程$`), map[Locale]string{
			ZhTW: "已結束 %s 個宿主機處理程序",
			En:   "Terminated %s host processes",
			Ja:   "%s 個のホストプロセスを終了しました",
		}),
		fmtPattern(regexp.MustCompile(`^已在后台启动命令 · (.+) \(PID (\d+)\)$`), map[Locale]string{
			ZhTW: "已在背景啟動命令 · %s (PID %s)",
			En:   "Started background command · %s (PID %s)",
			Ja:   "バックグラウンドコマンドを開始 · %s (PID %s)",
		}),
		fmtPattern(regexp.MustCompile(`^宿主机命令执行超时（已运行 ([^）]+) 秒）$`), map[Locale]string{
			ZhTW: "宿主機命令執行逾時（已執行 %s 秒）",
			En:   "Host command timed out after %s s",
			Ja:   "ホストコマンドがタイムアウトしました（経過 %s 秒）",
		}),
		fmtPattern(regexp.MustCompile(`^宿主机命令执行失败（退出码 (-?\d+)，耗时 ([^）]+) 秒）$`), map[Locale]string{
			ZhTW: "宿主機命令執行失敗（結束碼 %s，耗時 %s 秒）",
			En:   "Host command failed (exit %s, %s s)",
			Ja:   "ホストコマンドが失敗しました（終了コード %s、所要 %s 秒）",
		}),
		fmtPattern(regexp.MustCompile(`^宿主机命令执行完成（耗时 ([^）]+) 秒）$`), map[Locale]string{
			ZhTW: "宿主機命令執行完成（耗時 %s 秒）",
			En:   "Host command finished (%s s)",
			Ja:   "ホストコマンドが完了しました（所要 %s 秒）",
		}),
		fmtPattern(regexp.MustCompile(`^已新建 Bot「(.+)」\(([^)]+)\)$`), map[Locale]string{
			ZhTW: "已新建 Bot「%s」(%s)",
			En:   "Created Bot \"%s\" (%s)",
			Ja:   "Bot「%s」(%s) を作成しました",
		}),
		fmtPattern(regexp.MustCompile(`^已更新 Bot「(.+)」\(([^)]+)\)$`), map[Locale]string{
			ZhTW: "已更新 Bot「%s」(%s)",
			En:   "Updated Bot \"%s\" (%s)",
			Ja:   "Bot「%s」(%s) を更新しました",
		}),
		fmtPattern(regexp.MustCompile(`^已删除 Bot「(.+)」\(([^)]+)\)$`), map[Locale]string{
			ZhTW: "已刪除 Bot「%s」(%s)",
			En:   "Deleted Bot \"%s\" (%s)",
			Ja:   "Bot「%s」(%s) を削除しました",
		}),
		fmtPattern(regexp.MustCompile(`^已新建群聊「(.+)」\(([^)]+)\)$`), map[Locale]string{
			ZhTW: "已新建群聊「%s」(%s)",
			En:   "Created group \"%s\" (%s)",
			Ja:   "グループ「%s」(%s) を作成しました",
		}),
		fmtPattern(regexp.MustCompile(`^已删除群聊「(.+)」\(([^)]+)\)$`), map[Locale]string{
			ZhTW: "已刪除群聊「%s」(%s)",
			En:   "Deleted group \"%s\" (%s)",
			Ja:   "グループ「%s」(%s) を削除しました",
		}),
		fmtPattern(regexp.MustCompile(`^已在 Bot 工作区浏览器打开「(.+)」。$`), map[Locale]string{
			ZhTW: "已在 Bot 工作區瀏覽器開啟「%s」。",
			En:   "Opened \"%s\" in the Bot browser.",
			Ja:   "Bot ワークスペースブラウザで「%s」を開きました。",
		}),
		fmtPattern(regexp.MustCompile(`^网页截图 · (.+)\.jpg$`), map[Locale]string{
			ZhTW: "網頁截圖 · %s.jpg",
			En:   "Screenshot · %s.jpg",
			Ja:   "スクリーンショット · %s.jpg",
		}),
		fmtPattern(regexp.MustCompile(`^模型正在搜索公开网页 · (.+)$`), map[Locale]string{
			ZhTW: "模型正在搜尋公開網頁 · %s",
			En:   "Searching public web · %s",
			Ja:   "公開ウェブを検索中 · %s",
		}),
		fmtPattern(regexp.MustCompile(`^正在验证 MCP · (.+)$`), map[Locale]string{
			ZhTW: "正在驗證 MCP · %s",
			En:   "Verifying MCP · %s",
			Ja:   "MCP を検証中 · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已安装 Skill · (.+)$`), map[Locale]string{
			ZhTW: "已安裝 Skill · %s",
			En:   "Installed Skill · %s",
			Ja:   "Skill をインストール済み · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已保存浏览器录屏 · (.+)$`), map[Locale]string{
			ZhTW: "已儲存瀏覽器錄影 · %s",
			En:   "Saved browser recording · %s",
			Ja:   "ブラウザ録画を保存しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已保存保管库登录凭据 · (.+)$`), map[Locale]string{
			ZhTW: "已儲存保管庫登入憑證 · %s",
			En:   "Saved vault login · %s",
			Ja:   "ボールトのログイン情報を保存しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已写入保管库资料 · (.+)$`), map[Locale]string{
			ZhTW: "已寫入保管庫資料 · %s",
			En:   "Saved vault entry · %s",
			Ja:   "ボールト項目を保存しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已读取保管库资料 · (.+)$`), map[Locale]string{
			ZhTW: "已讀取保管庫資料 · %s",
			En:   "Read vault entry · %s",
			Ja:   "ボールト項目を読み取りました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已查看保管库凭据信息 · (.+)$`), map[Locale]string{
			ZhTW: "已檢視保管庫憑證資訊 · %s",
			En:   "Checked vault credential · %s",
			Ja:   "ボールト資格情報を確認しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已生成附件 · (.+)$`), map[Locale]string{
			ZhTW: "已產生附件 · %s",
			En:   "Generated attachment · %s",
			Ja:   "添付ファイルを生成しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已附带工作区文件 · (.+)$`), map[Locale]string{
			ZhTW: "已附帶工作區檔案 · %s",
			En:   "Attached workspace file · %s",
			Ja:   "ワークスペースファイルを添付しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已附带电脑文件 · (.+)$`), map[Locale]string{
			ZhTW: "已附帶電腦檔案 · %s",
			En:   "Attached host file · %s",
			Ja:   "ホストファイルを添付しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已列出目录 · (.+)$`), map[Locale]string{
			ZhTW: "已列出目錄 · %s",
			En:   "Listed directory · %s",
			Ja:   "ディレクトリ一覧を取得しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已搜索文件 · (.+)$`), map[Locale]string{
			ZhTW: "已搜尋檔案 · %s",
			En:   "Searched files · %s",
			Ja:   "ファイルを検索しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已读取文件 · (.+)$`), map[Locale]string{
			ZhTW: "已讀取檔案 · %s",
			En:   "Read file · %s",
			Ja:   "ファイルを読み取りました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已写入文件 · (.+)$`), map[Locale]string{
			ZhTW: "已寫入檔案 · %s",
			En:   "Wrote file · %s",
			Ja:   "ファイルに書き込みました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已修改文件 · (.+)$`), map[Locale]string{
			ZhTW: "已修改檔案 · %s",
			En:   "Edited file · %s",
			Ja:   "ファイルを編集しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已查看文件信息 · (.+)$`), map[Locale]string{
			ZhTW: "已檢視檔案資訊 · %s",
			En:   "Checked file info · %s",
			Ja:   "ファイル情報を確認しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已创建目录 · (.+)$`), map[Locale]string{
			ZhTW: "已建立目錄 · %s",
			En:   "Created directory · %s",
			Ja:   "ディレクトリを作成しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已复制 · (.+)$`), map[Locale]string{
			ZhTW: "已複製 · %s",
			En:   "Copied · %s",
			Ja:   "コピーしました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已移动 · (.+)$`), map[Locale]string{
			ZhTW: "已移動 · %s",
			En:   "Moved · %s",
			Ja:   "移動しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已删除 · (.+)$`), map[Locale]string{
			ZhTW: "已刪除 · %s",
			En:   "Deleted · %s",
			Ja:   "削除しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已执行桌面鼠标 · (.+)$`), map[Locale]string{
			ZhTW: "已執行桌面滑鼠 · %s",
			En:   "Host mouse action · %s",
			Ja:   "デスクトップマウス操作 · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已执行桌面键盘 · (.+)$`), map[Locale]string{
			ZhTW: "已執行桌面鍵盤 · %s",
			En:   "Host keyboard action · %s",
			Ja:   "デスクトップキーボード操作 · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已执行窗口操作 · (.+)$`), map[Locale]string{
			ZhTW: "已執行視窗操作 · %s",
			En:   "Window action · %s",
			Ja:   "ウィンドウ操作 · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已启动桌面应用 · (.+)$`), map[Locale]string{
			ZhTW: "已啟動桌面應用 · %s",
			En:   "Launched app · %s",
			Ja:   "アプリを起動しました · %s",
		}),
		fmtPattern(regexp.MustCompile(`^已停止后台命令 · (.+)$`), map[Locale]string{
			ZhTW: "已停止背景命令 · %s",
			En:   "Stopped background command · %s",
			Ja:   "バックグラウンドコマンドを停止しました · %s",
		}),
		// Errors with embedded identifiers
		fmtPattern(regexp.MustCompile(`^Skill ID「(.+)」格式无效$`), map[Locale]string{
			ZhTW: "Skill ID「%s」格式無效",
			En:   "Skill ID \"%s\" is invalid",
			Ja:   "Skill ID「%s」の形式が無効です",
		}),
		fmtPattern(regexp.MustCompile(`^未找到已启用的 MCP 服务「(.+)」，请先用 list_collaborator_bots 查看 available_mcp_servers$`), map[Locale]string{
			ZhTW: "未找到已啟用的 MCP 服務「%s」，請先用 list_collaborator_bots 檢視 available_mcp_servers",
			En:   "Enabled MCP server \"%s\" not found; check available_mcp_servers with list_collaborator_bots",
			Ja:   "有効な MCP サーバー「%s」が見つかりません。先に list_collaborator_bots で available_mcp_servers を確認してください",
		}),
		fmtPattern(regexp.MustCompile(`^未找到已启用的 Skill「(.+)」，请先用 list_collaborator_bots 查看 available_skills$`), map[Locale]string{
			ZhTW: "未找到已啟用的 Skill「%s」，請先用 list_collaborator_bots 檢視 available_skills",
			En:   "Enabled Skill \"%s\" not found; check available_skills with list_collaborator_bots",
			Ja:   "有効な Skill「%s」が見つかりません。先に list_collaborator_bots で available_skills を確認してください",
		}),
		{
			re: regexp.MustCompile(`^未启用 MCP 服务「(.+)」。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("未啟用 MCP 服務「%s」。%s", m[1], reason)
				case En:
					return fmt.Sprintf("MCP server \"%s\" is not enabled: %s", m[1], reason)
				case Ja:
					return fmt.Sprintf("MCP サーバー「%s」は無効です。%s", m[1], reason)
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^未能连接 MCP 服务「(.+)」。(.+)$`),
			fn: func(loc Locale, m []string) string {
				reason := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("未能連線 MCP 服務「%s」。%s", m[1], reason)
				case En:
					return fmt.Sprintf("Failed to connect to MCP server \"%s\": %s", m[1], reason)
				case Ja:
					return fmt.Sprintf("MCP サーバー「%s」に接続できませんでした。%s", m[1], reason)
				default:
					return m[0]
				}
			},
		},
		fmtPattern(regexp.MustCompile(`^skill "(.+)" 不存在或未启用$`), map[Locale]string{
			ZhTW: "skill %q 不存在或未啟用",
			En:   "Skill %q does not exist or is disabled",
			Ja:   "Skill %q は存在しないか無効です",
		}),
		fmtPattern(regexp.MustCompile(`^skill "(.+)" 未启用$`), map[Locale]string{
			ZhTW: "skill %q 未啟用",
			En:   "Skill %q is disabled",
			Ja:   "Skill %q は無効です",
		}),
		fmtPattern(regexp.MustCompile(`^Bot「(.+)」\(([^)]+)\) 当前正在工作、排队或等待人工接管，请先结束任务并交还浏览器后再删除$`), map[Locale]string{
			ZhTW: "Bot「%s」(%s) 目前正在工作、排隊或等待人工接管，請先結束任務並交還瀏覽器後再刪除",
			En:   "Bot \"%s\" (%s) is busy, queued, or waiting for manual control; finish the task and release the browser before deleting",
			Ja:   "Bot「%s」(%s) は実行中・待機中・手動操作待ちのため、タスクを終了してブラウザを返却してから削除してください",
		}),
		fmtPattern(regexp.MustCompile(`^Bot ([^ ]+) 不存在或已删除$`), map[Locale]string{
			ZhTW: "Bot %s 不存在或已刪除",
			En:   "Bot %s does not exist or has been deleted",
			Ja:   "Bot %s は存在しないか削除されています",
		}),
		fmtPattern(regexp.MustCompile(`^不支持数据库版本 (\d+)，当前版本为 (\d+)$`), map[Locale]string{
			ZhTW: "不支援資料庫版本 %s，目前版本為 %s",
			En:   "Unsupported database schema version %s (current version is %s)",
			Ja:   "データベースバージョン %s はサポートされていません（現在のバージョン: %s）",
		}),
		fmtPattern(regexp.MustCompile(`^磁盘可用空间不足（需要至少 (\d+) MiB，当前剩余 (\d+) MiB）$`), map[Locale]string{
			ZhTW: "磁碟可用空間不足（需要至少 %s MiB，目前剩餘 %s MiB）",
			En:   "Insufficient disk space (need at least %s MiB, %s MiB free)",
			Ja:   "ディスクの空き容量が不足しています（最低 %s MiB 必要、残り %s MiB）",
		}),
		fmtPattern(regexp.MustCompile(`^程序所在磁盘可用空间不足（需要至少 (\d+) MiB）$`), map[Locale]string{
			ZhTW: "程式所在磁碟可用空間不足（需要至少 %s MiB）",
			En:   "Insufficient disk space on executable volume (need at least %s MiB)",
			Ja:   "プログラム格納ドライブの空き容量が不足しています（最低 %s MiB 必要）",
		}),
		fmtPattern(regexp.MustCompile(`^磁盘可用空间不足（需要 (\d+) MiB，当前剩余 (\d+) MiB）$`), map[Locale]string{
			ZhTW: "磁碟可用空間不足（需要 %s MiB，目前剩餘 %s MiB）",
			En:   "Insufficient disk space (need %s MiB, %s MiB free)",
			Ja:   "ディスクの空き容量が不足しています（必要 %s MiB、残り %s MiB）",
		}),
		fmtPattern(regexp.MustCompile(`^Tailscale 端口 (\d+) 已有其他转发规则，请选择其他 HTTPS 端口$`), map[Locale]string{
			ZhTW: "Tailscale 連接埠 %s 已有其他轉發規則，請選擇其他 HTTPS 連接埠",
			En:   "Tailscale port %s already has another forwarding rule; choose a different HTTPS port",
			Ja:   "Tailscale ポート %s には既に別の転送ルールがあります。別の HTTPS ポートを選択してください",
		}),
		fmtPattern(regexp.MustCompile(`^访问地址 "(.+)" 必须是完整的 HTTP 或 HTTPS 源$`), map[Locale]string{
			ZhTW: "存取位址 %q 必須是完整的 HTTP 或 HTTPS 來源",
			En:   "Allowed origin %q must be a full HTTP or HTTPS origin",
			Ja:   "アクセスURL %q は完全な HTTP または HTTPS オリジンである必要があります",
		}),
		{
			re: regexp.MustCompile(`^无法监听 ([^：:]+(?::\d+)?)：(.+)$`),
			fn: func(loc Locale, m []string) string {
				detail := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("無法監聽 %s：%s", m[1], detail)
				case En:
					return fmt.Sprintf("Cannot listen on %s: %s", m[1], detail)
				case Ja:
					return fmt.Sprintf("%s で待ち受けできません：%s", m[1], detail)
				default:
					return m[0]
				}
			},
		},
		fmtPattern(regexp.MustCompile(`^更新包大小不匹配（期望 (\d+) 字节，实际 (\d+) 字节）$`), map[Locale]string{
			ZhTW: "更新包大小不符（預期 %s 位元組，實際 %s 位元組）",
			En:   "Update package size mismatch (expected %s bytes, got %s bytes)",
			Ja:   "アップデートパッケージのサイズが一致しません（期待 %s バイト、実際 %s バイト）",
		}),
		fmtPattern(regexp.MustCompile(`^更新清单未包含当前平台产物 \(([^)]+)\)$`), map[Locale]string{
			ZhTW: "更新清單未包含目前平台產物 (%s)",
			En:   "Update manifest does not contain an asset for %s",
			Ja:   "アップデートマニフェストに現在のプラットフォーム (%s) 用の成果物が含まれていません",
		}),
		fmtPattern(regexp.MustCompile(`^产物 "([^"]+)" 的文件名或下载地址无效$`), map[Locale]string{
			ZhTW: "產物 %q 的檔案名稱或下載位址無效",
			En:   "Asset %q has an invalid filename or download URL",
			Ja:   "成果物 %q のファイル名またはダウンロード URL が無効です",
		}),
		fmtPattern(regexp.MustCompile(`^产物 "([^"]+)" 的类型无效$`), map[Locale]string{
			ZhTW: "產物 %q 的類型無效",
			En:   "Asset %q has an invalid type",
			Ja:   "成果物 %q の種類が無効です",
		}),
		fmtPattern(regexp.MustCompile(`^产物 "([^"]+)" 文件大小无效$`), map[Locale]string{
			ZhTW: "產物 %q 檔案大小無效",
			En:   "Asset %q has an invalid file size",
			Ja:   "成果物 %q のファイルサイズが無効です",
		}),
		fmtPattern(regexp.MustCompile(`^产物 "([^"]+)" 缺少有效的 SHA-256 摘要$`), map[Locale]string{
			ZhTW: "產物 %q 缺少有效的 SHA-256 摘要",
			En:   "Asset %q is missing a valid SHA-256 digest",
			Ja:   "成果物 %q に有効な SHA-256 ダイジェストがありません",
		}),
		// Tray dynamic strings
		fmtPattern(regexp.MustCompile(`^Botora 正在运行（新版本 v(.+) 已就绪）$`), map[Locale]string{
			ZhTW: "Botora 正在執行（新版本 v%s 已就緒）",
			En:   "Botora is running (v%s ready to install)",
			Ja:   "Botora 実行中（新バージョン v%s 準備完了）",
		}),
		fmtPattern(regexp.MustCompile(`^安装更新 v(.+) 并重启$`), map[Locale]string{
			ZhTW: "安裝更新 v%s 並重新啟動",
			En:   "Install v%s & Restart",
			Ja:   "v%s をインストールして再起動",
		}),
		fmtPattern(regexp.MustCompile(`^发现新版本 v(.+)…$`), map[Locale]string{
			ZhTW: "發現新版本 v%s…",
			En:   "Update v%s Available…",
			Ja:   "新バージョン v%s が利用可能…",
		}),
		// Default Bot welcome/role strings
		fmtPattern(regexp.MustCompile(`^你好！我是「(.+)」。(.+)\n现在已经准备就绪，请问有什么需要我帮你的吗？$`), map[Locale]string{
			ZhTW: "你好！我是「%s」。%s\n現在已經準備就緒，請問有什麼需要我幫你的嗎？",
			En:   "Hello! I'm \"%s\". %s\nI'm ready to help—what would you like to work on?",
			Ja:   "こんにちは！「%s」です。%s\n準備が整いました。どのようなご用件でしょうか？",
		}),
		fmtPattern(regexp.MustCompile(`^你好！我是「(.+)」，已经准备就绪。请问有什么需要我帮你的吗？$`), map[Locale]string{
			ZhTW: "你好！我是「%s」，已經準備就緒。請問有什麼需要我幫你的嗎？",
			En:   "Hello! I'm \"%s\" and ready to help. What would you like to do?",
			Ja:   "こんにちは！「%s」です。準備が整いました。何かお手伝いできることはありますか？",
		}),
		fmtPattern(regexp.MustCompile(`^以「(.+)」为定位的专属 AI 助手，围绕相关主题提供信息梳理、问题解答与任务执行协助。$`), map[Locale]string{
			ZhTW: "以「%s」為定位的專屬 AI 助手，圍繞相關主題提供資訊梳理、問題解答與任務執行協助。",
			En:   "A dedicated AI assistant focused on \"%s\", providing information organization, Q&A, and task execution.",
			Ja:   "「%s」に特化した専属 AI アシスタントとして、情報整理・質問回答・タスク実行をサポートします。",
		}),
		{
			re: regexp.MustCompile(`^作为「(.+)」，(.+)$`),
			fn: func(loc Locale, m []string) string {
				base := Localize(loc, m[2])
				switch loc {
				case ZhTW:
					return fmt.Sprintf("作為「%s」，%s", m[1], base)
				case En:
					return fmt.Sprintf("As \"%s\": %s", m[1], base)
				case Ja:
					return fmt.Sprintf("「%s」として、%s", m[1], base)
				default:
					return m[0]
				}
			},
		},
		{
			re: regexp.MustCompile(`^(.+)无效$`),
			fn: func(loc Locale, m []string) string {
				label := Localize(loc, m[1])
				switch loc {
				case ZhTW:
					return label + "無效"
				case En:
					return strings.TrimSpace(label) + " is invalid"
				case Ja:
					return label + "が無効です"
				default:
					return m[0]
				}
			},
		},
	}
}

func matchPattern(loc Locale, msg string) (string, bool) {
	for _, rule := range patternRules {
		if m := rule.re.FindStringSubmatch(msg); m != nil {
			out := rule.fn(loc, m)
			if out != msg {
				return out, true
			}
		}
	}
	return "", false
}
