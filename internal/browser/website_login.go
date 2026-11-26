package browser

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// SubmitSavedLogin only inserts credentials into a compatible form in the
// current top-level document. It returns a status, never page data or CDP errors.
func (p *Page) SubmitSavedLogin(ctx context.Context, loginPage, username, password string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	const checkPage = `(() => { const u = new URL(location.href); u.search = ''; u.hash = ''; return u.href })()`
	current, err := pageRun(ctx, p, 3*time.Second, evaluateIsolated[string]("bothub-saved-login", nil, checkPage))
	if err != nil || current != loginPage || p.ManualState().Dialog != "" {
		return errors.New("当前页面已变化或有浏览器对话框，请重新观察")
	}
	// A tab may have run model-supplied scripts before this grant existed.
	// Use a fresh document before putting a credential into its DOM.
	if p.workspaceScriptUsed.Load() {
		if err := p.workspaceNavigateOnce(ctx, loginPage); err != nil {
			return errors.New("无法重新打开授权登录页，请使用人工接管")
		}
	}
	args, err := json.Marshal([]string{loginPage, username, password})
	if err != nil {
		return errors.New("无法准备登录凭据")
	}
	defer clear(args)
	outcome, err := pageRun(ctx, p, 5*time.Second, evaluateIsolated[string]("bothub-saved-login", nil, savedLoginScript+"("+string(args)+")"))
	if err != nil {
		return errors.New("无法确认登录表单是否已提交，请观察页面或人工接管")
	}
	switch outcome {
	case "submitted":
		return nil
	case "page_changed":
		return errors.New("未在授权登录页找到表单，请重新观察")
	case "validation":
		return errors.New("登录表单还有网站要求的输入，请检查页面")
	default:
		return errors.New("未找到唯一可用的同源登录表单，请使用人工接管")
	}
}

const savedLoginScript = `(([loginPage, username, password]) => {
  const here = new URL(location.href);
  here.search = '';
  here.hash = '';
  if (!isSecureContext || self !== top || here.href !== loginPage) return 'page_changed';

  const visible = (e) => {
    const r = e.getBoundingClientRect();
    return !e.matches(':disabled') && !e.closest('[inert]') &&
      r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < innerHeight &&
      r.right > 0 && r.left < innerWidth &&
      e.checkVisibility({visibilityProperty: true, opacityProperty: true});
  };
  const tokens = (e) => e.autocomplete.toLowerCase().split(/\s+/);
  const passwords = Array.from(document.querySelectorAll('input[type="password"]')).filter(visible);
  if (passwords.length !== 1) return 'no_form';
  const field = passwords[0];
  const form = field.form;
  if (!form || field.readOnly || !field.name || field.value || tokens(field).includes('new-password')) return 'no_form';
  const inputs = Array.from(form.elements).filter(e => e instanceof HTMLInputElement);
  if (inputs.filter(e => e.type === 'password').length !== 1) return 'no_form';

  let account;
  if (username) {
    const possible = inputs.filter(e => ['text','email','tel'].includes(e.type) && e.name &&
      !e.readOnly && !tokens(e).includes('one-time-code') && visible(e));
    const marked = possible.filter(e => tokens(e).includes('username'));
    const candidates = marked.length ? marked : possible;
    if (candidates.length !== 1) return 'no_form';
    account = candidates[0];
    if (account.name === field.name || (account.value && account.value !== username)) return 'no_form';
  }

  const buttons = Array.from(form.elements).filter(e =>
    (e instanceof HTMLButtonElement || e instanceof HTMLInputElement) && e.type === 'submit' && visible(e));
  if (buttons.length !== 1) return 'no_form';
  const button = buttons[0];
  const validDestination = () => {
    if (field.form !== form || button.form !== form || (account && account.form !== form)) return false;
    const method = button.getAttribute('formmethod') ?? form.getAttribute('method') ?? '';
    const target = button.getAttribute('formtarget') ?? form.getAttribute('target') ??
      document.querySelector('base[target]')?.getAttribute('target') ?? '';
    const action = button.getAttribute('formaction') ?? form.getAttribute('action');
    const address = new URL(action || location.href, document.baseURI);
    return method.toLowerCase() === 'post' && ['', '_self'].includes(target.toLowerCase()) &&
      !form.hasAttribute('novalidate') && !button.hasAttribute('formnovalidate') &&
      address.protocol === here.protocol && address.origin === here.origin && !address.username && !address.password;
  };
  if (!validDestination()) return 'no_form';

  const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
  const priorAccount = account?.value;
  let submitted = false;
  const mark = (event) => {
    if (!validDestination()) {
      event.preventDefault();
      return;
    }
    submitted = true;
  };
  try {
    if (account) setValue.call(account, username);
    setValue.call(field, password);
    if (!HTMLFormElement.prototype.checkValidity.call(form) || !validDestination()) return 'validation';
    form.addEventListener('submit', mark);
    HTMLElement.prototype.click.call(button);
    return submitted ? 'submitted' : 'validation';
  } finally {
    form.removeEventListener('submit', mark);
    setValue.call(field, '');
    if (account) setValue.call(account, priorAccount);
  }
})`
