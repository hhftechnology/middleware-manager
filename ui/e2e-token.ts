/**
 * The admin token the manager runs with in the browser tests, as a deployment
 * should. Every test sends it as a bearer token, as a script would, except
 * the sign-in test, which signs in through the page.
 */
export const adminToken = process.env.E2E_ADMIN_TOKEN ?? 'e2e-admin-token-0123456789'
