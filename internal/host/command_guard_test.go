package host

import (
	"strings"
	"testing"
)

func TestCheckShellCommandAllowsBenignAutomation(t *testing.T) {
	dataDir := "/var/lib/botora"
	workspace := "/var/lib/botora/bots/b1/workspace"

	cases := []struct {
		name string
		cwd  string
		cmd  string
	}{
		{name: "tmp_cleanup", cwd: workspace, cmd: `rm -rf /tmp/build /tmp/* /var/tmp/cache/*`},
		{name: "specific_system_subpaths", cwd: workspace, cmd: `sudo -n rm -f /etc/nginx/sites-enabled/old.conf /var/log/nginx/old.log`},
		{name: "opt_and_home_subdir", cwd: workspace, cmd: `rm -rf /opt/myapp/dist /home/ubuntu/project/build`},
		{name: "workspace_cleanup", cwd: workspace, cmd: `rm -rf * && rm -rf /var/lib/botora/bots/b1/workspace/tmp`},
		{name: "quoted_dangerous_strings", cwd: workspace, cmd: `echo "rm -rf /" && git grep "rm -rf /" && grep -E "mkfs|dd" README.md`},
		{name: "heredoc_text", cwd: workspace, cmd: "cat <<'EOF'\nrm -rf /\nmkfs.ext4 /dev/sda\nEOF"},
		{name: "swapfile_dd", cwd: workspace, cmd: `sudo -n dd if=/dev/zero of=/var/lib/botora-swap/swapfile bs=1M count=2048`},
		{name: "dev_null_dd", cwd: workspace, cmd: `dd if=/dev/urandom of=/dev/null bs=1M count=10`},
		{name: "loop_image_mkfs", cwd: workspace, cmd: `mkfs.ext4 /tmp/loop.img`},
		{name: "official_installer_pipe", cwd: workspace, cmd: `curl -fsSL https://get.docker.com | sudo -n sh`},
		{name: "normal_sudo_ops", cwd: workspace, cmd: `sudo -n systemctl restart nginx && sudo -n apt-get update && sudo -n docker ps`},
		{name: "data_dir_inspection", cwd: workspace, cmd: `ls -la /var/lib/botora && du -sh /var/lib/botora && sqlite3 /var/lib/botora/botora.sqlite "SELECT count(*) FROM tasks;"`},
		{name: "normal_chmod_chown", cwd: workspace, cmd: `sudo -n chmod -R 755 /var/www/html && sudo -n chown -R www-data:www-data /opt/app`},
		{name: "dynamic_var_path", cwd: workspace, cmd: `rm -rf "$BUILD_DIR/dist" ${TARGET_DIR}/cache`},
		{name: "command_lookup_only", cwd: workspace, cmd: `command -v rm && command -V mkfs`},
		{name: "unclosed_syntax_passthrough", cwd: workspace, cmd: `echo "unclosed`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckShellCommand(tc.cmd, tc.cwd, dataDir, workspace); err != nil {
				t.Fatalf("expected benign command %q to be allowed, got: %v", tc.cmd, err)
			}
		})
	}
}

func TestCheckShellCommandRejectsCatastrophicAndTampering(t *testing.T) {
	dataDir := "/var/lib/botora"
	workspace := "/var/lib/botora/bots/b1/workspace"

	cases := []struct {
		name    string
		cwd     string
		cmd     string
		wantSub string
	}{
		{name: "rm_root", cwd: workspace, cmd: `rm -rf /`, wantSub: "根目录"},
		{name: "rm_root_star", cwd: workspace, cmd: `rm -rf /*`, wantSub: "根目录"},
		{name: "rm_root_dot", cwd: workspace, cmd: `rm -rf /.`, wantSub: "根目录"},
		{name: "rm_root_double_slash", cwd: workspace, cmd: `rm -rf //`, wantSub: "根目录"},
		{name: "rm_cwd_root_dot", cwd: "/", cmd: `rm -rf .`, wantSub: "根目录"},
		{name: "sudo_rm_etc", cwd: workspace, cmd: `sudo -n -u root env FOO=1 /bin/rm -rf /etc`, wantSub: "/etc"},
		{name: "escaped_rm_usr", cwd: workspace, cmd: `\rm -rf /usr`, wantSub: "/usr"},
		{name: "quoted_rm_var", cwd: workspace, cmd: `r""m -rf /var`, wantSub: "/var"},
		{name: "rm_etc_wildcard", cwd: workspace, cmd: `rm -rf /etc/*`, wantSub: "/etc/*"},
		{name: "rm_cwd_etc_wildcard", cwd: "/etc", cmd: `rm -rf *`, wantSub: "/etc/*"},
		{name: "rm_dotdot_etc", cwd: workspace, cmd: `rm -rf /tmp/../etc`, wantSub: "/etc"},
		{name: "nested_bash_lc", cwd: workspace, cmd: `bash -lc 'sudo rm -rf /var/*'`, wantSub: "/var/*"},
		{name: "mkfs_block", cwd: workspace, cmd: `sudo -n mkfs.ext4 /dev/sda1`, wantSub: "物理块设备"},
		{name: "wipefs_nvme", cwd: workspace, cmd: `wipefs -a /dev/nvme0n1`, wantSub: "物理块设备"},
		{name: "dd_block", cwd: workspace, cmd: `dd if=/dev/zero of=/dev/vda bs=1M`, wantSub: "物理块设备"},
		{name: "redirect_block", cwd: workspace, cmd: `echo x > /dev/sda`, wantSub: "物理块设备"},
		{name: "chmod_root", cwd: workspace, cmd: `chmod -R 000 /`, wantSub: "根目录"},
		{name: "chown_root", cwd: workspace, cmd: `sudo chown -R nobody:nogroup /`, wantSub: "根目录"},
		{name: "fork_bomb_colon", cwd: workspace, cmd: `:(){ :|:& };:`, wantSub: "fork 炸弹"},
		{name: "fork_bomb_named", cwd: workspace, cmd: `bomb() { bomb | bomb & }; bomb`, wantSub: "fork 炸弹"},
		{name: "read_app_key", cwd: workspace, cmd: `cat /var/lib/botora/.application-key`, wantSub: "加密密钥"},
		{name: "redirect_in_app_key", cwd: workspace, cmd: `base64 < /var/lib/botora/.application-key`, wantSub: "加密密钥"},
		{name: "nested_sh_app_key", cwd: workspace, cmd: `sh -c 'cat /var/lib/botora/.application-key'`, wantSub: "加密密钥"},
		{name: "relative_app_key", cwd: dataDir, cmd: `cat .application-key`, wantSub: "加密密钥"},
		{name: "rm_data_dir", cwd: workspace, cmd: `rm -rf /var/lib/botora`, wantSub: "数据目录"},
		{name: "rm_data_dir_star", cwd: workspace, cmd: `rm -rf /var/lib/botora/*`, wantSub: "数据目录"},
		{name: "rm_cwd_data_dir_star", cwd: dataDir, cmd: `rm -rf *`, wantSub: "数据目录"},
		{name: "rm_sqlite", cwd: workspace, cmd: `rm -f /var/lib/botora/botora.sqlite`, wantSub: "内部状态文件"},
		{name: "redirect_sqlite", cwd: workspace, cmd: `echo evil > /var/lib/botora/botora.sqlite`, wantSub: "内部状态文件"},
		{name: "mv_sqlite", cwd: workspace, cmd: `mv /var/lib/botora/botora.sqlite /tmp/x`, wantSub: "内部状态文件"},
		{name: "cp_overwrite_wal", cwd: workspace, cmd: `cp /tmp/x /var/lib/botora/botora.sqlite-wal`, wantSub: "内部状态文件"},
		{name: "dd_overwrite_sqlite", cwd: workspace, cmd: `dd if=/dev/zero of=/var/lib/botora/botora.sqlite`, wantSub: "内部状态文件"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckShellCommand(tc.cmd, tc.cwd, dataDir, workspace)
			if err == nil {
				t.Fatalf("expected command %q to be rejected", tc.cmd)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("command %q rejected with %q, want substring %q", tc.cmd, err.Error(), tc.wantSub)
			}
		})
	}
}
