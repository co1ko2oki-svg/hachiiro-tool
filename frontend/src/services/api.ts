import {
  AccountCheckResult,
  AccountGuildItem,
  AccountRelationshipItem,
  AccountTokens,
  AuthUser,
  CleanupJobStatus,
  DMChannelItem,
  DeleteJobStatus,
  DiscordUser,
  LogEntry,
  LyricStatusState,
  MultiTaskSummary,
  NitroSniperStatus,
  QuestDTO,
  QuestJob,
  SavedAccount,
  ServerCloneStatus,
  SoundboardSound,
  StreamStatus,
  UserSubscription,
  UpdateCheckResult,
  UsernameSniperSnapshot,
  VoiceAFKStatus,
  VoiceAudioStatus,
  VoiceChannelItem,
  VoiceGuildItem,
} from '../types';

const resolveHost = (): string => {
  if (typeof window === 'undefined') return 'localhost';
  return window.location.hostname || 'localhost';
};

const host = resolveHost();
const isSecure = typeof window !== 'undefined' && window.location.protocol === 'https:';
const httpProto = isSecure ? 'https' : 'http';
const wsProto = isSecure ? 'wss' : 'ws';

export const QUEST_API_URL = import.meta.env.VITE_QUEST_API_URL || `${httpProto}://${host}:3001`;
export const QUEST_WS_URL = import.meta.env.VITE_QUEST_WS_URL || `${wsProto}://${host}:3001/ws`;

export const STREAM_API_URL = import.meta.env.VITE_STREAM_API_URL || `${httpProto}://${host}:3000`;
export const STREAM_WS_URL = import.meta.env.VITE_STREAM_WS_URL || `${wsProto}://${host}:3000/ws`;

type UnauthorizedListener = (message: string) => void;
const unauthorizedListeners = new Set<UnauthorizedListener>();

export function onDiscordUnauthorized(listener: UnauthorizedListener): () => void {
  unauthorizedListeners.add(listener);
  return () => {
    unauthorizedListeners.delete(listener);
  };
}

function checkDiscordUnauthorized(status: number, message: string) {
  if (status === 401 || /\(401\)|401:\s*Unauthorized/i.test(message)) {
    unauthorizedListeners.forEach((fn) => {
      try {
        fn(message);
      } catch {}
    });
  }
}

async function parseDiscordResponse<T>(res: Response, fallbackMsg: string): Promise<T> {
  const data = await res.json().catch(() => ({} as any));
  if (!res.ok) {
    const msg = data?.error || fallbackMsg;
    checkDiscordUnauthorized(res.status, msg);
    throw new Error(msg);
  }
  return data as T;
}

export const questApi = {
  async getOAuthConfig(): Promise<{
    plan: { id: string; name: string };
    oauth: {
      discordConfigured: boolean;
      discordClientId: string | null;
      discordAuthUrl: string | null;
      discordBotInviteUrl: string | null;
    };
  }> {
    const res = await fetch(
      `${QUEST_API_URL}/api/auth/oauth/config?redirectUri=${encodeURIComponent(window.location.origin)}`
    );
    if (!res.ok) throw new Error('Không thể tải cấu hình OAuth2');
    return res.json();
  },

  async checkHealth(): Promise<{ status: string; uptime: number }> {
    const res = await fetch(`${QUEST_API_URL}/api/health`);
    if (!res.ok) throw new Error(`Health check failed: ${res.status}`);
    return res.json();
  },

  async oauthLogin(payload: {
    provider?: 'discord';
    id?: string;
    username?: string;
    email?: string;
    avatarUrl?: string | null;
    code?: string;
    accessToken?: string;
    redirectUri?: string;
  }): Promise<{
    success: boolean;
    sessionToken: string;
    account: AuthUser;
    subscription: UserSubscription | null;
    error?: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/oauth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) {
      throw new Error(data.error || 'Đăng nhập OAuth2 thất bại');
    }
    return data;
  },

  async loginWithOAuthCode(code: string, redirectUri?: string) {
    const origin = redirectUri || (typeof window !== 'undefined' ? window.location.origin : undefined);
    return this.oauthLogin({ code, redirectUri: origin });
  },

  async startDiscordWebLogin(): Promise<{
    ok: boolean;
    sessionId: string;
    status: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/discord-web/start`, {
      method: 'POST',
    });
    const text = await res.text();
    let data: any = null;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new Error(`Endpoint Discord Web chưa sẵn sàng (HTTP ${res.status}).`);
    }
    if (!res.ok || !data.ok) {
      throw new Error(data?.error || `Không thể mở cửa sổ Discord Web (HTTP ${res.status})`);
    }
    return data;
  },

  async getDiscordWebLoginStatus(sessionId: string): Promise<{
    ok?: boolean;
    status: 'pending' | 'completed' | 'cancelled' | 'error' | 'expired';
    token?: string;
    sessionToken?: string;
    account?: AuthUser;
    subscription?: UserSubscription | null;
    error?: string;
  }> {
    const res = await fetch(
      `${QUEST_API_URL}/api/auth/discord-web/status?sessionId=${encodeURIComponent(sessionId)}`
    );
    const data = await res.json();
    if (!res.ok && !data?.status) {
      throw new Error(data?.error || `Lỗi kiểm tra phiên Discord Web (HTTP ${res.status})`);
    }
    return data;
  },

  async cancelDiscordWebLogin(sessionId: string): Promise<void> {
    await fetch(`${QUEST_API_URL}/api/auth/discord-web/cancel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ sessionId }),
    }).catch(() => {});
  },

  async discordCredentialsLogin(payload: {
    email?: string;
    password?: string;
    ticket?: string;
    code?: string;
    captchaKey?: string;
    captchaRqtoken?: string;
  }): Promise<{
    ok: boolean;
    token?: string;
    sessionToken?: string;
    account?: AuthUser;
    subscription?: UserSubscription | null;
    mfaRequired?: boolean;
    ticket?: string;
    captchaRequired?: boolean;
    captchaSitekey?: string;
    captchaRqdata?: string;
    captchaRqtoken?: string;
    captchaService?: string;
    cookie?: string;
    error?: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/discord-login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const text = await res.text();
    let data: any = null;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new Error(`Backend trả về lỗi HTTP ${res.status}. Vui lòng khởi động lại backend Go.`);
    }
    if (!res.ok) {
      throw new Error(data?.error || `Đăng nhập Discord thất bại (HTTP ${res.status})`);
    }
    if (!data.ok && !data.mfaRequired && !data.captchaRequired) {
      throw new Error(data?.error || 'Đăng nhập Discord thất bại');
    }
    return data;
  },

  async startDiscordQR(): Promise<{
    ok: boolean;
    sessionId: string;
    qrUrl: string;
    qrImage: string;
    status: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/discord-qr/start`, {
      method: 'POST',
    });
    const text = await res.text();
    let data: any = null;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new Error(`Endpoint QR chưa sẵn sàng (HTTP ${res.status}). Vui lòng khởi động lại backend Go.`);
    }
    if (!res.ok || !data.ok) {
      throw new Error(data?.error || `Không thể tạo mã QR Discord (HTTP ${res.status})`);
    }
    return data;
  },

  async getDiscordQRStatus(sessionId: string): Promise<{
    sessionId: string;
    status: 'pending' | 'scanned' | 'captcha' | 'completed' | 'cancelled' | 'expired' | 'error';
    scannedUser?: { id: string; username: string; avatarUrl?: string };
    captchaRequired?: boolean;
    captchaSitekey?: string;
    captchaRqdata?: string;
    captchaRqtoken?: string;
    captchaService?: string;
    token?: string;
    cookie?: string;
    error?: string;
  }> {
    const res = await fetch(
      `${QUEST_API_URL}/api/auth/discord-qr/status?sessionId=${encodeURIComponent(sessionId)}`
    );
    const text = await res.text();
    let data: any = null;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new Error(`Không thể kiểm tra trạng thái QR (HTTP ${res.status})`);
    }
    if (!res.ok) {
      throw new Error(data?.error || 'Không thể kiểm tra trạng thái QR');
    }
    return data;
  },

  async submitDiscordQRCaptcha(sessionId: string, captchaKey: string): Promise<{
    sessionId: string;
    status: 'pending' | 'scanned' | 'captcha' | 'completed' | 'cancelled' | 'expired' | 'error';
    captchaRequired?: boolean;
    captchaSitekey?: string;
    captchaRqdata?: string;
    captchaRqtoken?: string;
    captchaService?: string;
    token?: string;
    cookie?: string;
    error?: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/discord-qr/captcha`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ sessionId, captchaKey }),
    });
    const text = await res.text();
    let data: any = null;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new Error(`Lỗi xác thực Captcha QR (HTTP ${res.status})`);
    }
    if (!res.ok) {
      throw new Error(data?.error || 'Xác thực Captcha QR thất bại');
    }
    return data;
  },

  async cancelDiscordQR(sessionId: string): Promise<void> {
    await fetch(`${QUEST_API_URL}/api/auth/discord-qr/cancel`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ sessionId }),
    }).catch(() => {});
  },

  async startBadgeFarm(payload: {
    token?: string;
    cookie?: string;
    mode: 'playtime' | 'played' | 'both';
    hours?: number;
    games?: string[];
  }) {
    return this.startBadgeBoost(payload);
  },

  async stopBadgeFarm(token: string) {
    return this.stopBadgeBoost(token);
  },

  async claimQuest(token: string, questId: string) {
    return this.claimReward(token, questId);
  },

  async verifySubscription(sessionToken: string): Promise<{
    verified: boolean;
    authenticated: boolean;
    hasActivePlan: boolean;
    daysRemaining: number;
    domainTarget: string;
    account: AuthUser | null;
    subscription: UserSubscription | null;
  }> {
    const res = await fetch(
      `${QUEST_API_URL}/api/subscription/verify?session=${encodeURIComponent(sessionToken)}`,
      {
        headers: {
          Authorization: `Bearer ${sessionToken}`,
        },
      }
    );
    if (!res.ok) {
      throw new Error('Không thể xác minh trạng thái gói từ Database');
    }
    return res.json();
  },

  async saveAccountTokens(
    sessionToken: string,
    tokens: Partial<AccountTokens>
  ): Promise<{
    success: boolean;
    account: AuthUser;
    verifiedDiscordUser?: DiscordUser | null;
    subscription: UserSubscription | null;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/account/tokens`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${sessionToken}`,
      },
      body: JSON.stringify({
        sessionToken,
        ...tokens,
      }),
    });
    const data = await res.json();
    if (!res.ok) {
      throw new Error(data.error || 'Không thể lưu cấu hình Token vào Database');
    }
    return data;
  },

  async verifyToken(token: string): Promise<{ valid: boolean; user?: DiscordUser; error?: string }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/verify`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return res.json();
  },

  async getQuests(token: string): Promise<{ quests: QuestDTO[]; questEnrollmentBlockedUntil: string | null }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/list`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Failed to fetch quests');
  },

  async enrollQuest(token: string, questId: string): Promise<{ success: boolean; quest: QuestDTO }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/${questId}/enroll`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Failed to enroll quest');
  },

  async startQuest(token: string, questId: string): Promise<{ success: boolean; job: QuestJob }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/${questId}/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Failed to start quest');
  },

  async stopQuest(token: string, questId: string): Promise<{ success: boolean }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/${questId}/stop`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return res.json();
  },

  async startAllQuests(token: string): Promise<{ success: boolean; startedCount: number; jobs: QuestJob[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/start-all`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Failed to start all quests');
  },

  async stopAllQuests(token: string): Promise<{ success: boolean; stoppedCount: number }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/stop-all`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return res.json();
  },

  async claimReward(token: string, questId: string): Promise<{ success: boolean; message: string }> {
    const res = await fetch(`${QUEST_API_URL}/api/quests/${questId}/claim`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return res.json();
  },

  async getJobs(token?: string): Promise<{ jobs: QuestJob[] }> {
    const url = token ? `${QUEST_API_URL}/api/quests/jobs?token=${encodeURIComponent(token)}` : `${QUEST_API_URL}/api/quests/jobs`;
    const res = await fetch(url);
    return res.json();
  },

  async getLogs(): Promise<{ logs: LogEntry[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/logs`);
    return res.json();
  },

  async getBadgeCredentials(): Promise<{
    hasToken: boolean;
    hasCookie: boolean;
    tokenMasked: string;
    cookieMasked: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/badges/credentials`);
    if (!res.ok) return { hasToken: false, hasCookie: false, tokenMasked: '', cookieMasked: '' };
    return res.json();
  },

  async saveBadgeCredentials(payload: {
    token?: string;
    cookie?: string;
  }): Promise<{
    success: boolean;
    hasToken: boolean;
    hasCookie: boolean;
    tokenMasked: string;
    cookieMasked: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/badges/credentials`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    return res.json();
  },

  async startBadgeBoost(payload: {
    token?: string;
    cookie?: string;
    mode: 'playtime' | 'played' | 'both';
    hours?: number;
    games?: string[];
  }): Promise<{ success: boolean; message: string; job: any }> {
    const res = await fetch(`${QUEST_API_URL}/api/badges/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({}));
      throw new Error(err.error || 'Không thể bắt đầu cày giờ chơi');
    }
    return res.json();
  },

  async getBadgeStatus(token: string): Promise<{ running: boolean; job: any }> {
    const res = await fetch(
      `${QUEST_API_URL}/api/badges/status?token=${encodeURIComponent(token)}`
    );
    if (!res.ok) return { running: false, job: null };
    return res.json();
  },

  async stopBadgeBoost(token: string): Promise<{ success: boolean; job: any }> {
    const res = await fetch(`${QUEST_API_URL}/api/badges/stop`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return res.json();
  },

  // Multi-Account Manager
  async listSavedAccounts(): Promise<{ users: SavedAccount[]; activeUserId: string | null }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/users`);
    if (!res.ok) throw new Error('Không thể tải danh sách tài khoản');
    return res.json();
  },

  async switchSavedAccount(id: string): Promise<{
    success: boolean;
    user: SavedAccount;
    sessionToken: string;
    account: AuthUser;
    subscription: UserSubscription | null;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/switch`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id }),
    });
    const data = await res.json();
    if (!res.ok || !data.success) throw new Error(data.error || 'Không thể chuyển tài khoản');
    return data;
  },

  async deleteSavedAccount(id: string): Promise<void> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/users/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
    if (!res.ok) throw new Error('Không thể xóa tài khoản');
  },

  async checkSavedAccounts(id?: string): Promise<{ results: AccountCheckResult[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/users/check`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(id ? { id } : {}),
    });
    if (!res.ok) throw new Error('Không thể kiểm tra trạng thái tài khoản');
    return res.json();
  },

  async importAccountTokens(tokens: string[]): Promise<{ imported: number; failed: string[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/auth/users/import`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ tokens }),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Import token thất bại');
    return data;
  },

  // Voice AFK & Soundboard
  async getVoiceAFKStatus(): Promise<VoiceAFKStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Voice AFK');
    return res.json();
  },

  async startVoiceAFK(payload: {
    token: string;
    guildId: string;
    channelId: string;
    selfMute: boolean;
    selfDeaf: boolean;
    autoReconnect: boolean;
  }): Promise<VoiceAFKStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể vào phòng thoại');
    return data;
  },

  async stopVoiceAFK(): Promise<VoiceAFKStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể rời phòng thoại');
    return res.json();
  },

  async getVoiceGuilds(token: string): Promise<{ guilds: VoiceGuildItem[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/guilds`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Không thể tải danh sách server');
  },

  async getVoiceChannels(token: string, guildId: string): Promise<{ channels: VoiceChannelItem[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/channels`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, guildId }),
    });
    return parseDiscordResponse(res, 'Không thể tải danh sách kênh thoại');
  },

  async listSoundboardSounds(token: string, guildId?: string): Promise<{ sounds: SoundboardSound[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/soundboard`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, guildId: guildId || '' }),
    });
    return parseDiscordResponse(res, 'Không thể tải Soundboard');
  },

  async playSoundboardSound(payload: {
    token: string;
    channelId: string;
    soundId: string;
    sourceGuildId?: string;
  }): Promise<void> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/soundboard/play`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || 'Không thể phát âm thanh Soundboard');
  },

  // Message Deleter (DM / Channel)
  async listDMChannels(token: string): Promise<{ dms: DMChannelItem[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/deleter/dms`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Không thể tải danh sách tin nhắn riêng');
  },

  async getDeleterStatus(): Promise<DeleteJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/deleter/status`);
    if (!res.ok) throw new Error('Không thể lấy tiến độ xóa tin nhắn');
    return res.json();
  },

  async startDeleterJob(payload: {
    token: string;
    mode: 'user_dm' | 'channel' | 'all_dms';
    targetId?: string;
    limit?: number;
    minDelayMs: number;
    maxDelayMs: number;
  }): Promise<DeleteJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/deleter/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể bắt đầu xóa tin nhắn');
    return data;
  },

  async stopDeleterJob(): Promise<DeleteJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/deleter/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng tiến trình xóa');
    return res.json();
  },

  // Account Cleanup / Reset, HypeSquad & Lyric Status
  async getCleanupStatus(): Promise<CleanupJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/cleanup/status`);
    if (!res.ok) throw new Error('Không thể lấy tiến độ dọn dẹp');
    return res.json();
  },

  async startCleanupJob(payload: {
    token: string;
    action: 'leave_guilds' | 'remove_friends' | 'unblock_users' | 'reset_account';
    deleteOwned?: boolean;
  }): Promise<CleanupJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/cleanup/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể khởi chạy tác vụ');
    return data;
  },

  async stopCleanupJob(): Promise<CleanupJobStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/cleanup/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng tác vụ');
    return res.json();
  },

  async listAccountGuilds(token: string): Promise<{ guilds: AccountGuildItem[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/guilds/list`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    return parseDiscordResponse(res, 'Không thể tải danh sách Server');
  },

  async leaveSingleGuild(payload: {
    token: string;
    guildId: string;
    deleteOwned?: boolean;
    isOwner?: boolean;
  }): Promise<void> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/guilds/leave`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || 'Không thể rời Server');
  },

  async listAccountRelationships(
    token: string,
    kind: 'friends' | 'blocked'
  ): Promise<{ items: AccountRelationshipItem[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/relationships/list`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, kind }),
    });
    return parseDiscordResponse(res, 'Không thể tải danh sách');
  },

  async deleteSingleRelationship(token: string, userId: string): Promise<void> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/relationships/delete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, userId }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || 'Không thể xử lý người dùng');
  },

  async setHypeSquadHouse(token: string, houseId: number): Promise<void> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/hypesquad`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, houseId }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || 'Không thể đổi nhà HypeSquad');
  },

  async getLyricStatus(): Promise<LyricStatusState> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/lyric/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Lyric');
    return res.json();
  },

  async startLyricStatus(payload: {
    token: string;
    lines: string[];
    emoji?: string;
    presence?: string;
    intervalSec: number;
  }): Promise<LyricStatusState> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/lyric/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể bật status lyric');
    return data;
  },

  async stopLyricStatus(token?: string): Promise<LyricStatusState> {
    const res = await fetch(`${QUEST_API_URL}/api/tools/lyric/stop`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(token ? { token } : {}),
    });
    if (!res.ok) throw new Error('Không thể dừng status lyric');
    return res.json();
  },

  async shutdownApp(): Promise<void> {
    if (typeof (window as any).__hachiiroQuit === 'function') {
      await (window as any).__hachiiroQuit();
      return;
    }
    await fetch(`${QUEST_API_URL}/api/system/shutdown`, { method: 'POST' }).catch(() => {});
  },

  async getGatewayMetrics(): Promise<{
    currentState: string;
    lastRttMs: number;
    lastDialMs: number;
    totalConnects: number;
    totalReconnects: number;
    identifiesSent: number;
    totalResumes: number;
    heartbeatsSent: number;
    heartbeatAcks: number;
    eventsDispatched: number;
    eventQueueDepth: number;
    lastCloseCode: number;
    lastDisconnectReason?: string;
    userTag?: string;
  }> {
    const res = await fetch(`${QUEST_API_URL}/api/gateway/metrics`);
    if (!res.ok) throw new Error('Không thể tải Gateway metrics');
    return res.json();
  },

  async reconnectGateway(token?: string): Promise<{ ok: boolean }> {
    const res = await fetch(`${QUEST_API_URL}/api/gateway/reconnect`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token: token || '' }),
    });
    return res.json();
  },

  // Server Cloner
  async getClonerStatus(): Promise<ServerCloneStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/cloner/status`);
    if (!res.ok) throw new Error('Không thể lấy tiến độ Server Cloner');
    return res.json();
  },

  async startCloner(payload: {
    token: string;
    sourceId: string;
    destId?: string;
    newName?: string;
    cloneRoles: boolean;
    cloneChannels: boolean;
    cloneEmojis: boolean;
    clearDest: boolean;
  }): Promise<ServerCloneStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/cloner/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể bắt đầu Server Cloner');
    return data;
  },

  async stopCloner(): Promise<ServerCloneStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/cloner/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng Server Cloner');
    return res.json();
  },

  // Nitro & Decor Auto-Sniper
  async getNitroSniperStatus(): Promise<NitroSniperStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/nitro/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Nitro & Decor Sniper');
    return res.json();
  },

  async startNitroSniper(payload: {
    claimToken: string;
    listenTokens: string[];
    webhookUrl?: string;
  }): Promise<NitroSniperStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/nitro/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể bật Nitro & Decor Sniper');
    return data;
  },

  async stopNitroSniper(): Promise<NitroSniperStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/nitro/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng Nitro & Decor Sniper');
    return res.json();
  },

  // Username Sniper
  async getUsernameSniperStatus(): Promise<UsernameSniperSnapshot> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/username/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Username Sniper');
    return res.json();
  },

  async startUsernameSniper(payload: {
    mode: string;
    generation: string;
    concurrency: number;
    delayMs: number;
    timeoutMs: number;
    maxRetries: number;
    skipChecked?: boolean;
    rotating?: boolean;
    webhookUrl?: string;
    customNames?: string;
    proxiesText?: string;
  }): Promise<UsernameSniperSnapshot> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/username/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể khởi động Username Sniper');
    return data;
  },

  async stopUsernameSniper(): Promise<UsernameSniperSnapshot> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/username/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng Username Sniper');
    return res.json();
  },

  async pauseUsernameSniper(): Promise<UsernameSniperSnapshot> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/username/pause`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể tạm dừng Username Sniper');
    return res.json();
  },

  async checkUsernameProxies(proxiesText?: string): Promise<UsernameSniperSnapshot> {
    const res = await fetch(`${QUEST_API_URL}/api/sniper/username/proxy-check`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ proxiesText: proxiesText || '' }),
    });
    if (!res.ok) throw new Error('Không thể kiểm tra proxy');
    return res.json();
  },

  // Multi-Task Concurrent Hub
  async getMultiStatus(): Promise<MultiTaskSummary> {
    const res = await fetch(`${QUEST_API_URL}/api/multi/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Multi-Task');
    return res.json();
  },

  async startMultiTasks(payload: {
    accountIds: string[];
    runQuests: boolean;
    runPlaytime: boolean;
    playtimeMode?: string;
    playtimeHours?: number;
    runSniper: boolean;
    webhookUrl?: string;
    runLyric: boolean;
    lyricLines?: string[];
    lyricEmoji?: string;
  }): Promise<{ ok: boolean; started: string[]; summary: MultiTaskSummary }> {
    const res = await fetch(`${QUEST_API_URL}/api/multi/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể chạy Multi-Task');
    return data;
  },

  async stopMultiTasks(): Promise<{ ok: boolean; summary: MultiTaskSummary }> {
    const res = await fetch(`${QUEST_API_URL}/api/multi/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng Multi-Task');
    return res.json();
  },

  // GitHub Auto-Update
  async checkForUpdate(): Promise<UpdateCheckResult> {
    const res = await fetch(`${QUEST_API_URL}/api/system/update/check`);
    if (!res.ok) throw new Error('Không thể kiểm tra cập nhật GitHub');
    return res.json();
  },

  async applyUpdate(payload?: { downloadUrl?: string; sha256?: string }): Promise<{ ok: boolean; message: string }> {
    const res = await fetch(`${QUEST_API_URL}/api/system/update/apply`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload || {}),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể cập nhật tự động');
    return data;
  },

  // Voice Audio Player (Go Opus RTP)
  async listAudioFiles(): Promise<{ files: string[] }> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/audio/files`);
    if (!res.ok) return { files: [] };
    return res.json();
  },

  async getVoiceAudioStatus(): Promise<VoiceAudioStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/audio/status`);
    if (!res.ok) throw new Error('Không thể lấy trạng thái Voice Audio');
    return res.json();
  },

  async playVoiceAudio(payload: {
    token: string;
    guildId: string;
    channelId: string;
    source: string;
    loop: boolean;
  }): Promise<VoiceAudioStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/audio/play`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Không thể phát âm thanh');
    return data;
  },

  async stopVoiceAudio(): Promise<VoiceAudioStatus> {
    const res = await fetch(`${QUEST_API_URL}/api/voice/audio/stop`, { method: 'POST' });
    if (!res.ok) throw new Error('Không thể dừng phát âm thanh');
    return res.json();
  },
};

export const streamApi = {
  async getStatus(): Promise<StreamStatus> {
    const res = await fetch(`${STREAM_API_URL}/api/status`);
    if (!res.ok) throw new Error(`Stream status failed: ${res.status}`);
    return res.json();
  },

  async updateTokens(payload: {
    mainToken: string;
    viewerToken: string;
    guildId?: string;
    videoChannelId?: string;
    prefix?: string;
    cmdChannelId?: string;
    adminIds?: string;
  }): Promise<{ success: boolean; message: string; status: StreamStatus }> {
    const res = await fetch(`${STREAM_API_URL}/api/config/tokens`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = await res.json();
    if (!res.ok || !data.success) {
      throw new Error(data.message || 'Không thể lưu 2 Token cho StreamBot');
    }
    return data;
  },

  async playVideo(urlOrTitle: string): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/player/play`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ source: urlOrTitle, query: urlOrTitle }),
    });
    return res.json();
  },

  async stopStream(): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/player/stop`, {
      method: 'POST',
    });
    return res.json();
  },

  async stopVideo(): Promise<{ success: boolean }> {
    return this.stopStream();
  },

  async toggleLoop(loop: boolean): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/player/loop`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ loop }),
    });
    return res.json();
  },

  async getVideos(): Promise<{ videos: Array<{ name: string; size: string | number; formattedSize?: string; duration?: number }> }> {
    const res = await fetch(`${STREAM_API_URL}/api/videos`);
    return res.json();
  },

  async toggleFarm(enable: boolean): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/farm/toggle-auto`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ autoWatch: enable }),
    });
    return res.json();
  },

  async stopFarm(): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/farm/stop`, {
      method: 'POST',
    });
    return res.json();
  },

  async startFarm(): Promise<{ success: boolean }> {
    const res = await fetch(`${STREAM_API_URL}/api/farm/watch`, {
      method: 'POST',
    });
    return res.json();
  },
};
