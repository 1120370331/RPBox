export type EmailPurpose = 'verify' | 'reset'
export type ChallengeFormat = 'image' | 'audio'

export interface CaptchaProof {
  captcha_id: string
  captcha_answer: string
}

export interface EmailChallenge {
  required: boolean
  captcha_id?: string
  media?: string
  expires_in?: number
}

export interface MailConfirmation {
  message: string
}

export function createEmailVerification(request: <T>(path: string, options: RequestInit) => Promise<T>) {
  function post<T>(path: string, payload: object) {
    return request<T>(path, { method: 'POST', body: JSON.stringify(payload) })
  }

  return {
    async challenge(email: string, purpose: EmailPurpose, format: ChallengeFormat, lang: string) {
      try {
        return await post<EmailChallenge>('/auth/captcha', { email, purpose, format, lang })
      } catch (error) {
        // A newer client can run against the previous API during rollout.
        // The send endpoint independently enforces the server's current policy.
        if ((error as { status?: number })?.status === 404) return { required: false } as EmailChallenge
        throw error
      }
    },
    sendVerificationCode(email: string, proof?: CaptchaProof) {
      return post<MailConfirmation>('/auth/send-code', { email, ...proof })
    },
    forgotPassword(email: string, proof?: CaptchaProof) {
      return post<MailConfirmation>('/auth/forgot-password', { email, ...proof })
    },
  }
}

export type EmailVerificationAPI = ReturnType<typeof createEmailVerification>
