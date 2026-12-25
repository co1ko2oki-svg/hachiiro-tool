import React, { useState, useEffect, useCallback, useRef, useMemo } from 'react';
import { AlertTriangle, Download, RefreshCw, Terminal, User } from 'lucide-react';
import { Sidebar } from './components/Sidebar';
import { DashboardOverview } from './components/DashboardOverview';
import { QuestDashboard } from './components/QuestDashboard';
import { StreamDashboard } from './components/StreamDashboard';
import { BadgeDashboard } from './components/BadgeDashboard';
import { VoiceDashboard } from './components/VoiceDashboard';
import { VoiceAudioDashboard } from './components/VoiceAudioDashboard';
import { DeleterDashboard } from './components/DeleterDashboard';
import { ServerClonerDashboard } from './components/ServerClonerDashboard';
import { NitroSniperDashboard } from './components/NitroSniperDashboard';
import { UsernameSniperDashboard } from './components/UsernameSniperDashboard';
import {
  CleanupModuleDashboard,
  LyricStatusDashboard,
} from './components/AccountToolsDashboard';
import { AccountsDashboard } from './components/AccountsDashboard';
import { TerminalLogs } from './components/TerminalLogs';
import { LoginModal } from './components/LoginModal';
import { LoginPage } from './components/LoginPage';
import { StatusBadge } from './components/ui';
import { ToastProvider, useToast } from './components/Toast';
import {
  AccountTokens,
  AuthUser,
  QuestDTO,
  QuestJob,
  LogEntry,
  NavTabId,
  StreamStatus,
  UserSubscription,
} from './types';
import { questApi, streamApi, onDiscordUnauthorized, QUEST_WS_URL, STREAM_WS_URL } from './services/api';

const VALID_TABS: NavTabId[] = [
  'home',
  'quests',
  'stream',
  'badges',
  'voice',
  'voice_audio',
  'deleter',
  'server_cloner',
  'leave_servers',
  'remove_friends',
  'unblock_users',
  'lyric',
  'nitro_sniper',
  'username_sniper',
  'accounts',
  'logs',
];

const TAB_TITLES: Record<NavTabId, string> = {
  home: 'Tổng quan',
  quests: 'Discord Quests',
  stream: 'Treo Stream & Viewer Farm',
  badges: 'Cày Giờ Chơi',
  voice: 'Voice AFK & Soundboard',
  voice_audio: 'Voice Audio Player',
  deleter: 'Message Purger',
  server_cloner: 'Server Cloner',
  leave_servers: 'Rời Server & Reset',
  remove_friends: 'Xóa Bạn Bè',
  unblock_users: 'Bỏ Block User',
  lyric: 'Status Lyric',
  nitro_sniper: 'Nitro & Decor Auto-Sniper',
  username_sniper: 'Username Sniper',
  accounts: 'Cày Multi & Tài khoản',
  logs: 'Gateway & Nhật ký',
};

const getTabFromHash = (): NavTabId => {
  const hash = window.location.hash.replace('#', '').toLowerCase() as NavTabId;
  return VALID_TABS.includes(hash) ? hash : 'home';
};

const mergeLogs = (existing: LogEntry[], incoming: LogEntry[]): LogEntry[] => {
  if (incoming.length === 0) return existing;
  const seen = new Set(existing.map((l) => `${l.timestamp}_${l.message}`));
  const newLogs = incoming.filter((l) => !seen.has(`${l.timestamp}_${l.message}`));
  if (newLogs.length === 0) return existing;
  const combined = [...existing, ...newLogs];
  return combined.length > 400 ? combined.slice(-400) : combined;
};

const AppContent: React.FC = () => {
  const { toast } = useToast();
  const [activeTab, setActiveTab] = useState<NavTabId>(getTabFromHash);
  const oauthHandledRef = useRef(false);

  const [sessionToken, setSessionToken] = useState<string>(
    () => localStorage.getItem('hachiiro_session_token') || ''
  );

  const [user, setUser] = useState<AuthUser | null>(() => {
    try {
      const saved = localStorage.getItem('hachiiro_oauth_user');
      return saved ? JSON.parse(saved) : null;
    } catch {
      return null;
    }
  });

  const [token, setToken] = useState<string>(
    () => localStorage.getItem('hachiiro_discord_token') || ''
  );

  const [quests, setQuests] = useState<QuestDTO[]>([]);
  const [jobs, setJobs] = useState<Map<string, QuestJob>>(new Map());
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [streamStatus, setStreamStatus] = useState<StreamStatus | null>(null);

  const [questConnected, setQuestConnected] = useState(false);
  const [streamConnected, setStreamConnected] = useState(false);
  const [loadingQuests, setLoadingQuests] = useState(false);
  const [loadingStream, setLoadingStream] = useState(false);
  const [isLoginModalOpen, setIsLoginModalOpen] = useState(false);
  const [tokenInvalid, setTokenInvalid] = useState(false);
  const [tokenErrorMsg, setTokenErrorMsg] = useState<string | null>(null);
  const [updateInfo, setUpdateInfo] = useState<{
    currentVersion: string;
    latestVersion: string;
    updateAvailable: boolean;
    downloadUrl?: string;
    sha256?: string;
    releaseUrl?: string;
  } | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [applyingUpdate, setApplyingUpdate] = useState(false);
  const verifiedTokenRef = useRef<string>('');

  const handleCheckUpdate = useCallback(
    async (notifyIfLatest = false) => {
      setCheckingUpdate(true);
      try {
        const res = await questApi.checkForUpdate();
        setUpdateInfo(res);
        if (res.updateAvailable) {
          toast.info(`Có phiên bản mới v${res.latestVersion} trên GitHub!`);
        } else if (notifyIfLatest) {
          toast.success(
            res.error
              ? res.error
              : `Đang dùng phiên bản mới nhất (v${res.currentVersion})`
          );
        }
      } catch (err: any) {
        if (notifyIfLatest) toast.error(err?.message || 'Kiểm tra cập nhật thất bại');
      } finally {
        setCheckingUpdate(false);
      }
    },
    [toast]
  );

  const handleApplyUpdate = useCallback(async () => {
    if (!updateInfo?.downloadUrl) return;
    setApplyingUpdate(true);
    try {
      const res = await questApi.applyUpdate({
        downloadUrl: updateInfo.downloadUrl,
        sha256: updateInfo.sha256,
      });
      toast.success(res.message || 'Đang tải bản mới & khởi động lại...');
    } catch (err: any) {
      toast.error(err?.message || 'Cập nhật thất bại');
      setApplyingUpdate(false);
    }
  }, [toast, updateInfo]);

  useEffect(() => {
    handleCheckUpdate(false);
  }, [handleCheckUpdate]);

  useEffect(() => {
    return onDiscordUnauthorized((msg) => {
      setTokenInvalid(true);
      setTokenErrorMsg(msg || 'Discord API Error (401): Token đã hết hạn hoặc bị thu hồi.');
      setQuests([]);
    });
  }, []);

  const handleSaveAuth = useCallback(
    (newUser: AuthUser | null, newSessionToken: string, _newSub: UserSubscription | null) => {
      setUser(newUser);
      setSessionToken(newSessionToken);
      setTokenInvalid(false);
      setTokenErrorMsg(null);
      verifiedTokenRef.current = '';

      if (newUser && newSessionToken) {
        localStorage.setItem('hachiiro_oauth_user', JSON.stringify(newUser));
        localStorage.setItem('hachiiro_session_token', newSessionToken);
        if (newUser.tokens?.questToken) {
          setToken(newUser.tokens.questToken);
          localStorage.setItem('hachiiro_discord_token', newUser.tokens.questToken);
        }
      } else {
        localStorage.removeItem('hachiiro_oauth_user');
        localStorage.removeItem('hachiiro_session_token');
        localStorage.removeItem('hachiiro_discord_token');
        localStorage.removeItem('hachiiro_discord_cookie');
        localStorage.removeItem('arychi_oauth_user');
        localStorage.removeItem('arychi_session_token');
        localStorage.removeItem('arychi_discord_token');
        setToken('');
      }
    },
    []
  );

  const handleUpdateAccountTokens = useCallback((tokens: Partial<AccountTokens>) => {
    if (tokens.questToken !== undefined) {
      setToken(tokens.questToken);
      localStorage.setItem('hachiiro_discord_token', tokens.questToken);
    }
    setUser((prev) => {
      if (!prev) return null;
      const updated: AuthUser = {
        ...prev,
        tokens: {
          questToken: tokens.questToken ?? prev.tokens?.questToken ?? '',
          streamMainToken: tokens.streamMainToken ?? prev.tokens?.streamMainToken ?? '',
          streamViewerToken: tokens.streamViewerToken ?? prev.tokens?.streamViewerToken ?? '',
          streamGuildId: tokens.streamGuildId ?? prev.tokens?.streamGuildId,
          streamChannelId: tokens.streamChannelId ?? prev.tokens?.streamChannelId,
          prefix: tokens.prefix ?? prev.tokens?.prefix,
          commandChannelId: tokens.commandChannelId ?? prev.tokens?.commandChannelId,
          adminIds: tokens.adminIds ?? prev.tokens?.adminIds,
        },
      };
      localStorage.setItem('hachiiro_oauth_user', JSON.stringify(updated));
      return updated;
    });
  }, []);

  const handleSaveQuestToken = useCallback(
    (newToken: string, updatedTokens?: Partial<AccountTokens>) => {
      setToken(newToken);
      setTokenInvalid(false);
      setTokenErrorMsg(null);
      verifiedTokenRef.current = '';
      localStorage.setItem('hachiiro_discord_token', newToken);
      if (updatedTokens) {
        handleUpdateAccountTokens(updatedTokens);
      }
    },
    [handleUpdateAccountTokens]
  );

  const verifySession = useCallback(async (tok: string) => {
    if (!tok) return;
    try {
      const res = await questApi.verifySubscription(tok);
      if (res.authenticated && res.account) {
        setUser(res.account);
        localStorage.setItem('hachiiro_oauth_user', JSON.stringify(res.account));
        if (res.account.tokens?.questToken) {
          setToken(res.account.tokens.questToken);
          localStorage.setItem('hachiiro_discord_token', res.account.tokens.questToken);
        }
      }
    } catch {
      // Offline fallback
    }
  }, []);

  useEffect(() => {
    if (sessionToken) {
      verifySession(sessionToken);
    }
  }, [sessionToken, verifySession]);

  useEffect(() => {
    const onHashChange = () => setActiveTab(getTabFromHash());
    window.addEventListener('hashchange', onHashChange);
    return () => window.removeEventListener('hashchange', onHashChange);
  }, []);

  useEffect(() => {
    if (oauthHandledRef.current) return;
    const urlParams = new URLSearchParams(window.location.search);
    const code = urlParams.get('code');
    if (!code) return;
    oauthHandledRef.current = true;

    questApi
      .loginWithOAuthCode(code)
      .then((res) => {
        handleSaveAuth(res.account, res.sessionToken, res.subscription);
        const cleanUrl = new URL(window.location.href);
        cleanUrl.searchParams.delete('code');
        cleanUrl.searchParams.delete('state');
        cleanUrl.searchParams.delete('guild_id');
        cleanUrl.searchParams.delete('permissions');
        window.history.replaceState({}, '', cleanUrl.toString());
        toast.success(`Đã kết nối tài khoản Discord: @${res.account.username}`);
      })
      .catch((err) => {
        toast.error(`Xác thực Discord OAuth2 thất bại: ${err?.message || 'Mã code hết hạn'}`);
      });
  }, [handleSaveAuth, toast]);

  const handleSelectTab = useCallback((tab: NavTabId) => {
    setActiveTab(tab);
    window.location.hash = `#${tab}`;
  }, []);

  const loadQuests = useCallback(
    async (silent = false, tokenOverride?: string) => {
      const activeToken = tokenOverride || token || user?.tokens?.questToken || '';
      if (!activeToken) return;
      if (!silent) setLoadingQuests(true);
      try {
        const data = await questApi.getQuests(activeToken);
        setQuests(data.quests || []);
        setTokenInvalid(false);
        setTokenErrorMsg(null);
      } catch (err: any) {
        const msg = err?.message || '';
        if (/\(401\)|Unauthorized/i.test(msg)) {
          setTokenInvalid(true);
          setTokenErrorMsg(msg);
          setQuests([]);
        }
      } finally {
        if (!silent) setLoadingQuests(false);
      }
    },
    [token, user?.tokens?.questToken]
  );

  // Validate active Discord token on login/startup so expired 401 tokens are caught immediately.
  useEffect(() => {
    const activeToken = (token || user?.tokens?.questToken || '').trim();
    if (!user || !activeToken) {
      verifiedTokenRef.current = '';
      return;
    }
    if (verifiedTokenRef.current === activeToken) return;
    verifiedTokenRef.current = activeToken;

    let cancelled = false;
    questApi
      .verifyToken(activeToken)
      .then((res) => {
        if (cancelled) return;
        if (!res.valid) {
          setTokenInvalid(true);
          setTokenErrorMsg(res.error || 'Token Discord đã hết hạn hoặc bị thu hồi (401).');
          setQuests([]);
        } else {
          setTokenInvalid(false);
          setTokenErrorMsg(null);
        }
      })
      .catch(() => {});

    return () => {
      cancelled = true;
    };
  }, [user, token]);

  const loadStreamStatus = useCallback(async (silent = false) => {
    if (!silent) setLoadingStream(true);
    try {
      const st = await streamApi.getStatus();
      setStreamStatus(st);
    } catch {
      // Ignore transient errors
    } finally {
      if (!silent) setLoadingStream(false);
    }
  }, []);

  // Quest WebSocket / IPC stream
  useEffect(() => {
    let ws: WebSocket | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout>;

    const connectQuestWS = () => {
      try {
        ws = new WebSocket(QUEST_WS_URL);
        ws.onopen = () => setQuestConnected(true);
        ws.onclose = () => {
          setQuestConnected(false);
          reconnectTimer = setTimeout(connectQuestWS, 3000);
        };
        ws.onerror = () => ws?.close();
        ws.onmessage = (event) => {
          try {
            const msg = JSON.parse(event.data);
            const payload = msg.data ?? msg.payload;
            if (
              (msg.type === 'job_progress' ||
                msg.type === 'job_started' ||
                msg.type === 'job_completed' ||
                msg.type === 'job_error') &&
              payload
            ) {
              const incoming = payload as QuestJob;
              setJobs((prev) => {
                const existing = prev.get(incoming.questId);
                if (
                  existing &&
                  existing.currentSeconds === incoming.currentSeconds &&
                  existing.status === incoming.status &&
                  existing.progressPercent === incoming.progressPercent &&
                  existing.message === incoming.message
                ) {
                  return prev;
                }
                const next = new Map(prev);
                next.set(incoming.questId, incoming);
                return next;
              });
            } else if ((msg.type === 'init' || msg.type === 'initial_state') && payload) {
              if (payload.quests) setQuests(payload.quests);
              if (payload.logs) setLogs((prev) => mergeLogs(prev, payload.logs));
            } else if (msg.type === 'telemetry:pulse') {
              // Continuous live pulse: keep WS alive & allow components to stay synced
              setQuestConnected(true);
            } else if (msg.type === 'log' && payload) {
              setLogs((prev) => mergeLogs(prev, [payload]));
            }
          } catch {
            // Ignore malformed payloads
          }
        };
      } catch {
        setQuestConnected(false);
        reconnectTimer = setTimeout(connectQuestWS, 5000);
      }
    };

    connectQuestWS();
    questApi
      .getLogs()
      .then((res) => {
        if (res.logs?.length) {
          setLogs((prev) => mergeLogs(prev, res.logs));
        }
      })
      .catch(() => {});
    return () => {
      if (ws) ws.close();
      clearTimeout(reconnectTimer);
    };
  }, []);

  // Stream WebSocket / IPC stream
  useEffect(() => {
    let ws: WebSocket | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout>;

    const connectStreamWS = () => {
      try {
        ws = new WebSocket(STREAM_WS_URL);
        ws.onopen = () => setStreamConnected(true);
        ws.onclose = () => {
          setStreamConnected(false);
          reconnectTimer = setTimeout(connectStreamWS, 3000);
        };
        ws.onerror = () => ws?.close();
        ws.onmessage = (event) => {
          try {
            const msg = JSON.parse(event.data);
            const payload = msg.data ?? msg.payload;
            if (msg.type === 'status' && payload && payload.stream) {
              setStreamStatus(payload);
            } else if (msg.type === 'log' && payload) {
              setLogs((prev) => mergeLogs(prev, [payload]));
            }
          } catch {
            // Ignore malformed payloads
          }
        };
      } catch {
        setStreamConnected(false);
        reconnectTimer = setTimeout(connectStreamWS, 5000);
      }
    };

    connectStreamWS();
    return () => {
      if (ws) ws.close();
      clearTimeout(reconnectTimer);
    };
  }, []);

  useEffect(() => {
    loadStreamStatus(false);
    const interval = setInterval(() => loadStreamStatus(true), 10000);
    return () => clearInterval(interval);
  }, [loadStreamStatus]);

  useEffect(() => {
    if (token) {
      loadQuests();
    }
  }, [token, loadQuests]);

  const runningQuestsCount = useMemo(
    () =>
      Array.from(jobs.values()).filter(
        (j) => j.status === 'running' || j.status === 'enrolling'
      ).length,
    [jobs]
  );

  const streamPlaying = Boolean(streamStatus?.stream?.playing);
  const hasQuestToken = Boolean(token || user?.tokens?.questToken);
  const hasStreamTokens = Boolean(
    (user?.tokens?.streamMainToken && user?.tokens?.streamViewerToken) ||
      (streamStatus?.config?.hasMainToken && streamStatus?.config?.hasViewerToken)
  );

  const handleOpenLoginModal = useCallback(() => setIsLoginModalOpen(true), []);
  const handleCloseLoginModal = useCallback(() => setIsLoginModalOpen(false), []);
  const handleClearLogs = useCallback(() => setLogs([]), []);

  if (!user) {
    return <LoginPage onSaveAuth={handleSaveAuth} />;
  }

  return (
    <div className="min-h-screen lg:h-screen lg:overflow-hidden flex flex-col lg:flex-row bg-canvas text-slate-100">
      <Sidebar
        activeTab={activeTab}
        onSelectTab={handleSelectTab}
        user={user}
        hasQuestToken={hasQuestToken}
        hasStreamTokens={hasStreamTokens}
        questConnected={questConnected}
        streamConnected={streamConnected}
        runningQuestsCount={runningQuestsCount}
        streamPlaying={streamPlaying}
        onOpenLoginModal={handleOpenLoginModal}
      />

      <div className="flex-1 min-w-0 min-h-0 flex flex-col lg:h-full lg:overflow-hidden">
        {/* Desktop App Top Header Bar */}
        <header className="hidden lg:flex h-12 px-6 border-b border-line bg-[#080B10]/95 backdrop-blur-md items-center justify-between gap-4 shrink-0">
          <div className="flex items-center gap-3 min-w-0">
            <span className="font-mono text-[11px] text-emerald-400">sys://hachiiro</span>
            <span className="text-[13px] font-semibold text-white truncate">
              {TAB_TITLES[activeTab]}
            </span>
            <span className="h-3.5 w-px bg-line" aria-hidden />
            <div className="flex items-center gap-2">
              <StatusBadge tone={tokenInvalid ? 'error' : questConnected ? 'ok' : 'error'} dot>
                {tokenInvalid ? 'Token hết hạn (401)' : questConnected ? 'Quest Online' : 'Quest Offline'}
              </StatusBadge>
              <StatusBadge tone={streamConnected ? (streamPlaying ? 'brand' : 'ok') : 'warn'} dot>
                Stream {streamPlaying ? 'Đang phát' : streamConnected ? 'Sẵn sàng' : 'Chờ'}
              </StatusBadge>
              {runningQuestsCount > 0 && (
                <StatusBadge tone="brand">{runningQuestsCount} quest đang chạy</StatusBadge>
              )}
            </div>
          </div>

          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={() =>
                updateInfo?.updateAvailable ? handleApplyUpdate() : handleCheckUpdate(true)
              }
              disabled={checkingUpdate || applyingUpdate}
              className={
                updateInfo?.updateAvailable
                  ? 'btn-primary btn-sm text-xs animate-pulse'
                  : 'btn-ghost btn-sm text-xs font-mono'
              }
              title="Kiểm tra cập nhật từ GitHub (co1ko2oki-svg/hachiiro-tool)"
            >
              <Download className={`w-3.5 h-3.5 ${checkingUpdate || applyingUpdate ? 'animate-bounce' : ''}`} />
              <span>
                {applyingUpdate
                  ? 'Đang cập nhật...'
                  : updateInfo?.updateAvailable
                  ? `Cập nhật v${updateInfo.latestVersion}`
                  : `v${updateInfo?.currentVersion || '2.0.0'}`}
              </span>
            </button>

            <button
              type="button"
              onClick={() => {
                loadQuests();
                loadStreamStatus();
              }}
              className="btn-ghost btn-sm text-xs"
              title="Đồng bộ dữ liệu"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingQuests ? 'animate-spin' : ''}`} />
              <span>Đồng bộ</span>
            </button>

            <button
              type="button"
              onClick={() => handleSelectTab('logs')}
              className={`btn-ghost btn-sm text-xs ${
                activeTab === 'logs' ? 'bg-overlay text-white' : ''
              }`}
            >
              <Terminal className="w-3.5 h-3.5" />
              <span>Nhật ký</span>
            </button>

            <button
              type="button"
              onClick={handleOpenLoginModal}
              className="h-7 px-2.5 rounded-md bg-raised hover:bg-overlay border border-line hover:border-line-strong text-xs font-medium text-slate-200 inline-flex items-center gap-1.5 transition-colors cursor-pointer"
            >
              {user.avatarUrl ? (
                <img
                  src={user.avatarUrl}
                  alt={user.username}
                  className="w-4 h-4 rounded-full object-cover"
                />
              ) : (
                <User className="w-3.5 h-3.5 text-[#8ea1ff]" />
              )}
              <span className="max-w-[120px] truncate">@{user.username}</span>
            </button>
          </div>
        </header>

        {/* Expired / Invalid Discord Token Banner */}
        {tokenInvalid && (
          <div className="px-4 sm:px-6 lg:px-8 py-2.5 bg-[#F23F43]/12 border-b border-[#F23F43]/30 flex flex-wrap items-center justify-between gap-3 shrink-0">
            <div className="flex items-center gap-2 text-xs text-[#fecdd3] min-w-0">
              <AlertTriangle className="w-4 h-4 text-[#F23F43] shrink-0" />
              <span className="truncate">
                Token Discord của <strong className="text-white">@{user.username}</strong> đã hết hạn hoặc bị thu hồi (401). Vui lòng lấy lại Token mới.
                {tokenErrorMsg ? ` (${tokenErrorMsg})` : ''}
              </span>
            </div>
            <button
              type="button"
              onClick={handleOpenLoginModal}
              className="btn-danger btn-sm shrink-0"
            >
              Đăng nhập lại / Cập nhật Token
            </button>
          </div>
        )}

        {/* Scrollable Workspace Content */}
        <main className="flex-1 min-w-0 min-h-0 lg:overflow-y-auto px-4 sm:px-6 lg:px-8 py-6 hacker-grid">
          <div key={activeTab} className="fade-in w-full max-w-[1280px] mx-auto">
            {activeTab === 'home' && (
              <DashboardOverview
                user={user}
                token={token}
                questConnected={questConnected}
                streamConnected={streamConnected}
                quests={quests}
                jobs={jobs}
                loadingQuests={loadingQuests}
                onRefreshQuests={loadQuests}
                streamStatus={streamStatus}
                onRefreshStream={loadStreamStatus}
                logs={logs}
                onNavigateTab={handleSelectTab}
              />
            )}

            {activeTab === 'quests' && (
              <QuestDashboard
                user={user}
                token={token}
                quests={quests}
                jobs={jobs}
                loading={loadingQuests}
                onRefresh={loadQuests}
              />
            )}

            {activeTab === 'stream' && (
              <StreamDashboard
                user={user}
                sessionToken={sessionToken}
                onUpdateAccountTokens={handleUpdateAccountTokens}
                status={streamStatus}
                loading={loadingStream}
                onRefresh={loadStreamStatus}
                streamConnected={streamConnected}
                logs={logs}
              />
            )}

            {activeTab === 'badges' && (
              <BadgeDashboard
                user={user}
                token={token}
                onSaveQuestToken={handleSaveQuestToken}
              />
            )}

            {activeTab === 'voice' && <VoiceDashboard user={user} token={token} />}

            {activeTab === 'voice_audio' && <VoiceAudioDashboard user={user} token={token} />}

            {activeTab === 'deleter' && <DeleterDashboard user={user} token={token} />}

            {activeTab === 'server_cloner' && <ServerClonerDashboard user={user} token={token} />}

            {activeTab === 'nitro_sniper' && <NitroSniperDashboard user={user} token={token} />}

            {activeTab === 'username_sniper' && <UsernameSniperDashboard />}

            {activeTab === 'leave_servers' && (
              <CleanupModuleDashboard user={user} token={token} mode="leave_servers" />
            )}

            {activeTab === 'remove_friends' && (
              <CleanupModuleDashboard user={user} token={token} mode="remove_friends" />
            )}

            {activeTab === 'unblock_users' && (
              <CleanupModuleDashboard user={user} token={token} mode="unblock_users" />
            )}

            {activeTab === 'lyric' && <LyricStatusDashboard user={user} token={token} />}

            {activeTab === 'accounts' && (
              <AccountsDashboard
                user={user}
                onSaveAuth={handleSaveAuth}
                onRefreshQuests={loadQuests}
              />
            )}

            {activeTab === 'logs' && <TerminalLogs logs={logs} onClear={handleClearLogs} />}
          </div>
        </main>
      </div>

      <LoginModal
        isOpen={isLoginModalOpen}
        onClose={handleCloseLoginModal}
        user={user}
        onSaveAuth={handleSaveAuth}
      />
    </div>
  );
};

export const App: React.FC = () => (
  <ToastProvider>
    <AppContent />
  </ToastProvider>
);

export default App;
