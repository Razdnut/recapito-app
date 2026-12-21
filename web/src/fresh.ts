import type { CredentialResult } from "./api";

/**
 * Credentials from a create or rotate that no screen has shown yet. They live
 * in memory only: the server never returns a credential again, and nothing is
 * written to browser storage.
 */
export const freshCredentials = new Map<string, CredentialResult>();
