// The device secret only appears in the explicit local pairing command.
// Neither it nor its stable digest is embedded in a distributed TRP3 item.
function hex(bytes: Uint8Array) {
  return Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
}

function deviceSecret(userId?: number) {
  if (!userId || !globalThis.crypto?.subtle) throw new Error('请登录后在安全环境中配对')
  const key = 'rpbox.itemPair.v1.' + userId
  let secret = localStorage.getItem(key)
  if (!secret || !/^[a-f0-9]{32}$/.test(secret)) {
    secret = hex(crypto.getRandomValues(new Uint8Array(16)))
    localStorage.setItem(key, secret)
  }
  return secret
}

export function itemPairCommand(userId?: number) {
  return '/rpbox pair ' + deviceSecret(userId)
}

export async function itemPairing(userId?: number) {
  try {
    const bytes = new TextEncoder().encode(deviceSecret(userId))
    return hex(new Uint8Array(await crypto.subtle.digest('SHA-512', bytes)))
  } catch {
    // Unpaired and older clients can still obtain the original export.
    return undefined
  }
}
