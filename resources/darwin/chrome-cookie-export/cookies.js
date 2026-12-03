const syncPermission = {origins: ['*://*/*'], permissions: ['nativeMessaging']};

function transferableCookies(cookies) {
  return cookies.filter((cookie) => cookie.name && !cookie.partitionKey).map((cookie) => ({
    name: cookie.name,
    value: cookie.value,
    domain: cookie.domain,
    path: cookie.path,
    hostOnly: cookie.hostOnly,
    secure: cookie.secure,
    httpOnly: cookie.httpOnly,
    sameSite: cookie.sameSite,
    expirationDate: cookie.expirationDate,
  }));
}
