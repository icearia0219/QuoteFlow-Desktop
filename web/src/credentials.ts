export const usernameHint = '3–20 位，例如 lin88'
export const passwordHint = '8–64 个字符'

// Validate the whole value on submit. Native maxlength can silently truncate
// a pasted password and counts UTF-16 units instead of the server's code points.
export function newCredentialsError(username: string, password: string) {
  if (!/^[a-zA-Z0-9._@-]{3,20}$/.test(username)) {
    return '用户名需为 3–20 位，仅支持英文字母、数字和 . _ @ -'
  }
  const length = Array.from(password).length
  if (length < 8 || length > 64) return '密码需为 8–64 个字符。'
  if (!password.trim()) return '密码不能全是空格。'
  return ''
}
