package cmd

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/raids-lab/crater/cli/internal/clierror"
	"github.com/raids-lab/crater/cli/internal/completion"
	"github.com/raids-lab/crater/cli/internal/i18n"
	"github.com/raids-lab/crater/cli/internal/output"
	"github.com/raids-lab/crater/cli/internal/session"
	"github.com/raids-lab/crater/cli/pkg/errorcodes"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// roleForAuthInfo 返回用于展示的权限级别字符串（与 auth ls 最后一列一致）。
func roleForAuthInfo(role string) string {
	if role == "" {
		return "-"
	}
	return role
}

// roleForActiveContext 根据 state 中匹配的 AuthInfo 解析当前激活账号的权限级别。
func roleForActiveContext(st session.State, ac session.ActiveContext) string {
	for _, info := range st.AuthInfos {
		if info.PlatformURL == ac.PlatformURL && info.Username == ac.Username && info.Method == ac.Method {
			return roleForAuthInfo(info.Role)
		}
	}
	return "-"
}

const (
	authModeBrowser = "browser"
	authModeLDAP    = "ldap"
	authModeNormal  = "normal"
	authModeDefault = authModeLDAP
)

// authLoginModes 为 login / 补全 / 校验共用的认证方式 token 有序列表（唯一来源）。
var authLoginModes = []string{authModeLDAP, authModeNormal, authModeBrowser}

func authModeOrdered() []string {
	return slices.Clone(authLoginModes)
}

func authModeValid(m string) bool {
	return slices.Contains(authLoginModes, m)
}

func authModeDescI18nKey(mode string) string {
	return "auth_mode_" + mode + "_desc"
}

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Authentication and credentials management",
	Long:  "Manage login sessions and switch between different saved credentials (platform, identity, and method).",
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return errUnknownSubcommand(cmd, args[0])
		}
		return cmd.Help()
	},
}

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Log in to a Crater platform instance",
	Long:  "Authenticate with a platform using Platform URL, Username, and Method.",
	RunE:  runAuthLogin,
}

var switchCmd = &cobra.Command{
	Use:   "switch",
	Short: "Switch active credentials",
	Long:  "Switch between different saved platform credentials with fuzzy matching and interactive selection.",
	RunE: func(cmd *cobra.Command, args []string) error {
		p, _ := cmd.Flags().GetString("platform")
		u, _ := cmd.Flags().GetString("username")
		m, _ := cmd.Flags().GetString("mode")
		m = strings.TrimSpace(m)
		if m != "" && !authModeValid(m) {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrInvalidFlagValue, Message: i18n.T("err_invalid_auth_mode", m)}
		}

		st, err := session.LoadState()
		if err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		active := st.ActiveContext
		if !viper.GetBool("json") && !viper.GetBool("no-interactive") {
			if active.PlatformURL != "" {
				fmt.Printf("%s\n", i18n.T("current_active_context", active.PlatformURL, active.Username, active.Method, roleForActiveContext(st, active)))
			} else {
				fmt.Println(i18n.T("no_active_context"))
			}
		}

		var candidates []session.AuthInfo
		for _, info := range st.AuthInfos {
			if info.PlatformURL == active.PlatformURL && info.Username == active.Username && info.Method == active.Method {
				continue
			}
			if (p == "" || info.PlatformURL == p) && (u == "" || info.Username == u) && (m == "" || info.Method == m) {
				candidates = append(candidates, info)
			}
		}

		if len(candidates) == 0 {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrNotFound, Message: i18n.T("err_not_found")}
		}

		var target session.AuthInfo
		if len(candidates) == 1 {
			target = candidates[0]
		} else {
			if viper.GetBool("no-interactive") {
				msg := i18n.T("err_multiple_matches") + "\n"
				for _, c := range candidates {
					msg += fmt.Sprintf("  - %s (%s, %s, %s)\n", c.PlatformURL, c.Username, c.Method, roleForAuthInfo(c.Role))
				}
				return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrInvalidFlagValue, Message: msg}
			}

			options := make([]string, len(candidates))
			for i, c := range candidates {
				options[i] = fmt.Sprintf("%s (%s, %s, %s)", c.PlatformURL, c.Username, c.Method, roleForAuthInfo(c.Role))
			}
			var selection string
			prompt := &survey.Select{
				Message: i18n.T("select_context"),
				Options: options,
			}
			if err := survey.AskOne(prompt, &selection); err != nil {
				return errSurveyOrSame(err)
			}
			for i, opt := range options {
				if opt == selection {
					target = candidates[i]
					break
				}
			}
		}

		next := session.ActiveContext{
			PlatformURL: target.PlatformURL,
			Username:    target.Username,
			Method:      target.Method,
		}
		if err := session.UpdateState(func(current *session.State) error {
			if _, ok := session.AuthInfoFor(*current, next); !ok {
				return session.ErrSessionChanged
			}
			current.ActiveContext = next
			return nil
		}); err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		if outputJSON {
			return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(map[string]interface{}{
				"active": next,
			}))
		}
		fmt.Printf("%s\n", i18n.T("switch_success", target.PlatformURL, target.Username, target.Method, roleForAuthInfo(target.Role)))
		return nil
	},
}

var lsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List all saved credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		p, _ := cmd.Flags().GetString("platform")
		u, _ := cmd.Flags().GetString("username")
		m, _ := cmd.Flags().GetString("mode")
		m = strings.TrimSpace(m)
		if m != "" && !authModeValid(m) {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrInvalidFlagValue, Message: i18n.T("err_invalid_auth_mode", m)}
		}

		st, err := session.LoadState()
		if err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		var filtered []session.AuthInfo
		active := st.ActiveContext
		for _, info := range st.AuthInfos {
			if (p == "" || info.PlatformURL == p) && (u == "" || info.Username == u) && (m == "" || info.Method == m) {
				filtered = append(filtered, info)
			}
		}

		if outputJSON {
			return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(map[string]interface{}{
				"active_context": active,
				"auth_infos":     session.PublicAuthInfos(filtered),
			}))
		}

		header := fmt.Sprintf("%s %s %s %s %s",
			i18n.PadRight(i18n.T("table_active"), 8),
			i18n.PadRight(i18n.T("table_platform"), 30),
			i18n.PadRight(i18n.T("table_username"), 15),
			i18n.PadRight(i18n.T("table_method"), 10),
			i18n.PadRight(i18n.T("table_privilege"), 10))
		fmt.Println(header)

		for _, info := range filtered {
			isActive := " "
			if info.PlatformURL == active.PlatformURL && info.Username == active.Username && info.Method == active.Method {
				isActive = "*"
			}
			row := fmt.Sprintf("%s %s %s %s %s",
				i18n.PadRight(isActive, 8),
				i18n.PadRight(info.PlatformURL, 30),
				i18n.PadRight(info.Username, 15),
				i18n.PadRight(info.Method, 10),
				i18n.PadRight(info.Role, 10))
			fmt.Println(row)
		}
		return nil
	},
}

var rmCmd = &cobra.Command{
	Use:   "rm",
	Short: "Remove saved credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		p, _ := cmd.Flags().GetString("platform")
		u, _ := cmd.Flags().GetString("username")
		m, _ := cmd.Flags().GetString("mode")
		m = strings.TrimSpace(m)
		if m != "" && !authModeValid(m) {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrInvalidFlagValue, Message: i18n.T("err_invalid_auth_mode", m)}
		}
		force, _ := cmd.Flags().GetBool("yes")
		noInter := viper.GetBool("no-interactive")

		st, err := session.LoadState()
		if err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		var toRemove []session.AuthInfo
		for _, info := range st.AuthInfos {
			if (p == "" || info.PlatformURL == p) && (u == "" || info.Username == u) && (m == "" || info.Method == m) {
				toRemove = append(toRemove, info)
			}
		}

		if len(toRemove) == 0 {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrNotFound, Message: i18n.T("err_not_found")}
		}

		if noInter && !force {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrMissingRequiredFlag, Message: i18n.T("err_missing_required", "yes", "yes")}
		}

		if !force {
			fmt.Println(i18n.T("remove_confirm_title"))
			for _, r := range toRemove {
				fmt.Printf("  - %s (%s, %s, %s)\n", r.PlatformURL, r.Username, r.Method, roleForAuthInfo(r.Role))
			}
			var confirm bool
			prompt := &survey.Confirm{Message: i18n.T("remove_confirm_ask"), Default: false}
			if err := survey.AskOne(prompt, &confirm); err != nil {
				return errSurveyOrSame(err)
			}
			if !confirm {
				return errOperationCancelled()
			}
		}

		removed := 0
		if err := session.UpdateState(func(current *session.State) error {
			targets := make(map[session.ActiveContext]bool, len(toRemove))
			for _, info := range toRemove {
				targets[authIdentity(info)] = true
			}
			remaining := current.AuthInfos[:0]
			for _, info := range current.AuthInfos {
				identity := authIdentity(info)
				if !targets[identity] {
					remaining = append(remaining, info)
					continue
				}
				removed++
				if identity == current.ActiveContext {
					current.ActiveContext = session.ActiveContext{}
				}
			}
			current.AuthInfos = remaining
			return nil
		}); err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		if outputJSON {
			return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(map[string]interface{}{
				"removed_count": removed,
			}))
		}
		fmt.Printf("%s\n", i18n.T("remove_success", removed))
		return nil
	},
}

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Log out of the active saved credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("yes")
		noInter := viper.GetBool("no-interactive")

		st, err := session.LoadState()
		if err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: i18n.T("err_config_write", err.Error())}
		}

		active := st.ActiveContext
		if active.PlatformURL == "" {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrNotFound, Message: i18n.T("err_no_active")}
		}

		if noInter && !force {
			return &clierror.Error{Category: errorcodes.CategoryUsage, Code: errorcodes.ErrMissingRequiredFlag, Message: i18n.T("err_missing_required", "yes", "yes")}
		}

		if !force {
			var confirm bool
			prompt := &survey.Confirm{Message: i18n.T("logout_confirm", active.PlatformURL, active.Username, active.Method, roleForActiveContext(st, active)), Default: true}
			if err := survey.AskOne(prompt, &confirm); err != nil {
				return errSurveyOrSame(err)
			}
			if !confirm {
				return errOperationCancelled()
			}
		}

		var next session.ActiveContext
		var nextRole string
		if err := session.UpdateState(func(current *session.State) error {
			remaining := current.AuthInfos[:0]
			for _, info := range current.AuthInfos {
				if authIdentity(info) != active {
					remaining = append(remaining, info)
				}
			}
			current.AuthInfos = remaining
			if current.ActiveContext == active {
				current.ActiveContext = session.ActiveContext{}
				if len(remaining) > 0 {
					current.ActiveContext = authIdentity(remaining[0])
				}
			}
			next = current.ActiveContext
			nextRole = roleForActiveContext(*current, next)
			return nil
		}); err != nil {
			return &clierror.Error{Category: errorcodes.CategorySystem, Code: errorcodes.ErrConfigWriteFailed, Message: err.Error()}
		}

		if outputJSON {
			return output.WriteSuccessJSON(os.Stdout, output.SuccessEnvelope(map[string]interface{}{
				"next_active": next,
			}))
		}
		if next.PlatformURL != "" {
			fmt.Printf("%s\n", i18n.T("logout_success_switched", next.PlatformURL, next.Username, next.Method, nextRole))
		} else {
			fmt.Println(i18n.T("logout_success_no_other"))
		}
		return nil
	},
}

func authIdentity(info session.AuthInfo) session.ActiveContext {
	return session.ActiveContext{PlatformURL: info.PlatformURL, Username: info.Username, Method: info.Method}
}

func init() {
	loginCmd.Flags().StringP("platform", "p", "", "Platform base URL")
	loginCmd.Flags().StringP("username", "u", "", "Username")
	loginCmd.Flags().StringP("mode", "m", authModeDefault, "Authentication mode")
	loginCmd.Flags().String("password", "", "Password")

	switchCmd.Flags().StringP("platform", "p", "", "Platform URL")
	switchCmd.Flags().StringP("username", "u", "", "Username")
	switchCmd.Flags().StringP("mode", "m", "", "Method")

	lsCmd.Flags().StringP("platform", "p", "", "Filter by platform")
	lsCmd.Flags().StringP("username", "u", "", "Filter by username")
	lsCmd.Flags().StringP("mode", "m", "", "Filter by method")

	rmCmd.Flags().StringP("platform", "p", "", "Filter platform")
	rmCmd.Flags().StringP("username", "u", "", "Filter username")
	rmCmd.Flags().StringP("mode", "m", "", "Filter method")
	rmCmd.Flags().BoolP("yes", "y", false, "Force removal")

	logoutCmd.Flags().BoolP("yes", "y", false, "Force logout")

	// Advanced completion: crater auth * --mode/-m（候选与 authLoginModes 一致）
	modeCompleter := func(ctx completion.Context) ([]completion.Candidate, error) {
		prefix := completion.CurrentWordPrefix(ctx)
		modes := authModeOrdered()
		out := make([]completion.Candidate, 0, len(modes))
		for _, m := range modes {
			if prefix != "" && !strings.HasPrefix(strings.ToLower(m), strings.ToLower(prefix)) {
				continue
			}
			out = append(out, completion.Candidate{
				Value:       m,
				Description: i18n.T(authModeDescI18nKey(m)),
			})
		}
		return out, nil
	}
	completion.RegisterFlagValue([]string{"auth", "login"}, "mode", modeCompleter)
	completion.RegisterFlagValue([]string{"auth", "switch"}, "mode", modeCompleter)
	completion.RegisterFlagValue([]string{"auth", "ls"}, "mode", modeCompleter)
	completion.RegisterFlagValue([]string{"auth", "rm"}, "mode", modeCompleter)

	authCmd.AddCommand(loginCmd)
	authCmd.AddCommand(switchCmd)
	authCmd.AddCommand(lsCmd)
	authCmd.AddCommand(rmCmd)
	authCmd.AddCommand(logoutCmd)
	rootCmd.AddCommand(authCmd)
}
