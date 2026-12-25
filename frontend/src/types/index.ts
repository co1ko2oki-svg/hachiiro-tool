export type AuthProvider = 'discord' | 'token';

export type NavTabId =
  | 'home'
  | 'quests'
  | 'stream'
  | 'badges'
  | 'voice'
  | 'voice_audio'
  | 'deleter'
  | 'server_cloner'
  | 'leave_servers'
  | 'remove_friends'
  | 'unblock_users'
  | 'lyric'
  | 'nitro_sniper'
  | 'username_sniper'
  | 'accounts'
  | 'logs';

export interface SavedAccount {
  id: string;
  username: string;
  discriminator?: string;
  avatarUrl: string | null;
  email?: string;
  token: string;
  type: string;
  createdAt: string;
  lastActiveAt: string;
}

export interface AccountCheckResult {
  id: string;
  username: string;
  live: boolean;
  error?: string;
}

export interface VoiceAFKStatus {
  running: boolean;
  connected: boolean;
  inVoice: boolean;
  guildId: string;
  channelId: string;
  userId: string;
  userTag: string;
  selfMute: boolean;
  selfDeaf: boolean;
  autoReconnect: boolean;
  reconnectCount: number;
  uptimeSeconds: number;
  lastError?: string;
}

export interface VoiceGuildItem {
  id: string;
  name: string;
  icon?: string;
}

export interface VoiceChannelItem {
  id: string;
  name: string;
  type: number;
}

export interface SoundboardSound {
  soundId: string;
  name: string;
  emojiName?: string;
  guildId?: string;
  volume: number;
  available: boolean;
  isDefault: boolean;
}

export interface DMChannelItem {
  id: string;
  type: number;
  recipientId?: string;
  displayName: string;
  avatarUrl?: string;
  lastMessageId?: string;
}

export interface AccountGuildItem {
  id: string;
  name: string;
  icon?: string;
  owner: boolean;
}

export interface AccountRelationshipItem {
  id: string;
  username: string;
  globalName?: string;
  displayName: string;
  avatarUrl?: string;
  type: number; // 1: friend, 2: blocked, 3: incoming, 4: outgoing
}

export interface ServerCloneStatus {
  running: boolean;
  status: 'idle' | 'running' | 'completed' | 'cancelled' | 'error';
  sourceId: string;
  destId: string;
  step: string;
  done: number;
  total: number;
  message?: string;
  lastError?: string;
}

export interface NitroSnipeRecord {
  code: string;
  category?: 'nitro' | 'decor';
  author: string;
  channelId?: string;
  guildId?: string;
  status: 'claimed' | 'already_redeemed' | 'invalid' | 'error' | 'detected';
  message: string;
  latencyMs: number;
  timestamp: string;
}

export interface NitroSniperStatus {
  running: boolean;
  activeClients: number;
  webhookUrl?: string;
  messagesScanned: number;
  codesDetected: number;
  claimedCount: number;
  decorClaimed?: number;
  serversScanned?: number;
  lastScanAt?: string;
  history: NitroSnipeRecord[];
}

export interface UsernameSetMode {
  mode: string;
  title: string;
  desc: string;
}

export interface UsernameSniperSnapshot {
  running: boolean;
  proxyChecking: boolean;
  config: {
    mode: string;
    generation: string;
    concurrency: number;
    delayMs: number;
    timeoutMs: number;
    maxRetries: number;
    skipChecked: boolean;
    webhookUrl: string;
    proxy: {
      rotating: boolean;
      minIntervalMs: number;
      maxIntervalMs: number;
    };
  };
  modes: UsernameSetMode[];
  proxyCount: number;
  stats: {
    requests: number;
    checked: number;
    available: number;
    taken: number;
    invalid: number;
    rateLimits: number;
    httpErrors: number;
    proxyErrors: number;
    timeouts: number;
    rps: number;
    checkRps: number;
    peakRps: number;
    avgRps: number;
    history?: number[];
    elapsedMs: number;
    active: number;
    target: number;
    paused: boolean;
    remaining: number;
    totalTargets: number;
    health?: { total: number; alive: number; ready: number; cooling: number };
    direct?: boolean;
    recentHits?: Array<{ name: string; status: string; tag: string; time?: string }>;
    recentChecks?: Array<{ name: string; status: string; tag: string }>;
    logs?: string[];
  };
  proxyCheck?: {
    total: number;
    done: number;
    live: number;
    rateLimited: number;
    dead: number;
    elapsedMs: number;
  };
  lastError?: string;
}

export interface UpdateCheckResult {
  currentVersion: string;
  latestVersion: string;
  updateAvailable: boolean;
  repoUrl: string;
  releaseUrl?: string;
  downloadUrl?: string;
  sha256?: string;
  notes?: string;
  checkedAt?: string;
  error?: string;
}

export interface MultiTaskSummary {
  updatedAt: number;
  questsRunning: number;
  playtimeActive: number;
  nitroSniper: NitroSniperStatus;
  usernameSniper: UsernameSniperSnapshot;
  lyric: LyricStatusState;
  voiceAfk: VoiceAFKStatus;
}

export interface VoiceAudioStatus {
  playing: boolean;
  status: 'idle' | 'connecting' | 'playing' | 'stopped' | 'error';
  source: string;
  guildId: string;
  channelId: string;
  loop: boolean;
  framesSent: number;
  elapsedSec: number;
  message?: string;
  lastError?: string;
}

export interface CleanupJobStatus {
  running: boolean;
  status: 'idle' | 'running' | 'completed' | 'cancelled' | 'error';
  action: 'leave_guilds' | 'remove_friends' | 'unblock_users' | 'reset_account' | string;
  total: number;
  done: number;
  success: number;
  failed: number;
  current?: string;
  message?: string;
  lastError?: string;
}

export interface LyricStatusState {
  running: boolean;
  currentLine: string;
  currentIndex: number;
  totalLines: number;
  intervalSec: number;
  emoji: string;
  presence: string;
  lastError?: string;
}

export interface DeleteJobStatus {
  running: boolean;
  status: 'idle' | 'scanning' | 'deleting' | 'completed' | 'cancelled' | 'error';
  mode: 'user_dm' | 'channel' | 'all_dms' | string;
  target: string;
  currentTarget?: string;
  scannedCount: number;
  foundCount: number;
  deletedCount: number;
  failedCount: number;
  lastDelayMs: number;
  message?: string;
  error?: string;
}

export interface DiscordUser {
  id: string;
  username: string;
  discriminator?: string;
  avatarUrl: string | null;
  email?: string;
  token?: string;
}

export interface AccountTokens {
  questToken: string;
  streamMainToken: string;
  streamViewerToken: string;
  streamGuildId?: string;
  streamChannelId?: string;
  prefix?: string;
  commandChannelId?: string;
  adminIds?: string;
}

export interface AuthUser {
  provider: AuthProvider;
  id: string;
  username: string;
  discriminator?: string;
  avatarUrl: string | null;
  email?: string;
  sessionToken?: string;
  token?: string;
  tokens?: AccountTokens;
  role?: 'admin' | 'user';
}

export interface QuestDTO {
  id: string;
  name: string;
  application: {
    id: string;
    name: string;
    iconUrl: string | null;
  };
  task: {
    type: string;
    targetSeconds: number;
    currentSeconds: number;
    progressPercent: number;
    remainingSeconds: number;
    remainingMinutes: number;
  };
  rewards: {
    name: string;
    assetUrl: string | null;
  };
  assets: {
    hero: string | null;
    banner: string | null;
    gameTile?: string | null;
  };
  status: {
    enrolled: boolean;
    completed: boolean;
    claimed: boolean;
    expired: boolean;
    expiresAt: string;
  };
}

export interface QuestJob {
  questId: string;
  tokenKey?: string;
  tokenMasked: string;
  questName: string;
  taskType: string;
  status: 'idle' | 'enrolling' | 'running' | 'completed' | 'cancelled' | 'error';
  progressPercent: number;
  currentSeconds: number;
  targetSeconds: number;
  remainingMinutes: number;
  message: string;
  startedAt: number;
  completedAt?: number;
}

export interface LogEntry {
  timestamp: string;
  level: 'info' | 'warn' | 'error' | 'success';
  message: string;
  questId?: string;
}

export interface StreamStatus {
  bot: {
    tag: string;
    id: string;
    isReady: boolean;
    ping: number;
  };
  stream: {
    joined: boolean;
    playing: boolean;
    isLooping: boolean;
    channelInfo?: {
      guildId: string;
      channelId: string;
    };
    currentQueueItem?: {
      title: string;
      url: string;
      duration?: number;
    };
  };
  farm: {
    isConfigured?: boolean;
    isOnline?: boolean;
    isWatching?: boolean;
    viewerTag?: string;
    currentSessionSeconds?: number;
    totalFarmedSeconds?: number;
    totalMinutesWatched?: number;
    formattedSessionTime?: string;
    formattedTotalTime?: string;
    activeChannelsCount?: number;
    autoWatch: boolean;
  };
  queue: {
    items: Array<{ title: string; url: string }>;
    totalDuration?: number;
  };
  config: Record<string, any> & {
    hasMainToken?: boolean;
    hasViewerToken?: boolean;
  };
}

export type PlanTierId = 'monthly_20k' | 'monthly_50k' | 'pro' | 'starter' | 'lifetime';

export interface UserSubscription {
  planId: PlanTierId;
  planName: string;
  pricePerMonth?: number;
  priceLabel: string;
  isActive?: boolean;
  daysRemaining?: number;
  totalMonthsPurchased?: number;
  activatedAt: string | null;
  expiresAt: string | null;
  botConnected: boolean;
  licenseKey: string | null;
}
