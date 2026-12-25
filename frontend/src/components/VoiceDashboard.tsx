import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Headphones,
  Loader2,
  MicOff,
  PhoneOff,
  RefreshCw,
  RotateCcw,
  Volume2,
  VolumeX,
} from 'lucide-react';
import { questApi } from '../services/api';
import {
  AuthUser,
  SoundboardSound,
  VoiceAFKStatus,
  VoiceChannelItem,
  VoiceGuildItem,
} from '../types';
import { useToast } from './Toast';
import { PageHeader, StatusDot, Switch } from './ui';

interface VoiceDashboardProps {
  user: AuthUser | null;
  token: string;
}

const formatDuration = (seconds: number): string => {
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;
  return `${h.toString().padStart(2, '0')}:${m.toString().padStart(2, '0')}:${s
    .toString()
    .padStart(2, '0')}`;
};

export const VoiceDashboard: React.FC<VoiceDashboardProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [status, setStatus] = useState<VoiceAFKStatus | null>(null);
  const [guilds, setGuilds] = useState<VoiceGuildItem[]>([]);
  const [channels, setChannels] = useState<VoiceChannelItem[]>([]);
  const [sounds, setSounds] = useState<SoundboardSound[]>([]);

  const [guildId, setGuildId] = useState('');
  const [channelId, setChannelId] = useState('');
  const [selfMute, setSelfMute] = useState(true);
  const [selfDeaf, setSelfDeaf] = useState(false);
  const [autoReconnect, setAutoReconnect] = useState(true);

  const [loadingGuilds, setLoadingGuilds] = useState(false);
  const [loadingChannels, setLoadingChannels] = useState(false);
  const [loadingSounds, setLoadingSounds] = useState(false);
  const [actionLoading, setActionLoading] = useState(false);
  const [playingSoundId, setPlayingSoundId] = useState<string | null>(null);
  const failedTokenRef = useRef<string | null>(null);

  const refreshStatus = useCallback(async () => {
    try {
      const st = await questApi.getVoiceAFKStatus();
      setStatus(st);
    } catch {
      // Ignore transient errors
    }
  }, []);

  useEffect(() => {
    refreshStatus();
    const timer = setInterval(refreshStatus, 2500);
    return () => clearInterval(timer);
  }, [refreshStatus]);

  const loadGuilds = useCallback(
    async (force = false) => {
      if (!activeToken) return;
      if (!force && failedTokenRef.current === activeToken) return;
      setLoadingGuilds(true);
      try {
        const res = await questApi.getVoiceGuilds(activeToken);
        failedTokenRef.current = null;
        setGuilds(res.guilds || []);
      } catch (err: any) {
        failedTokenRef.current = activeToken;
        toast.error(err?.message || 'Không thể tải danh sách Server');
      } finally {
        setLoadingGuilds(false);
      }
    },
    [activeToken, toast]
  );

  const loadChannels = useCallback(
    async (gid: string) => {
      if (!activeToken || !gid) {
        setChannels([]);
        return;
      }
      setLoadingChannels(true);
      try {
        const res = await questApi.getVoiceChannels(activeToken, gid);
        setChannels(res.channels || []);
        if (res.channels?.length > 0) {
          setChannelId((prev) =>
            res.channels.some((c) => c.id === prev) ? prev : res.channels[0].id
          );
        }
      } catch (err: any) {
        toast.error(err?.message || 'Không thể tải kênh thoại');
      } finally {
        setLoadingChannels(false);
      }
    },
    [activeToken, toast]
  );

  const loadSounds = useCallback(
    async (gid?: string, force = false) => {
      if (!activeToken) return;
      if (!force && failedTokenRef.current === activeToken) return;
      setLoadingSounds(true);
      try {
        const res = await questApi.listSoundboardSounds(activeToken, gid);
        setSounds(res.sounds || []);
      } catch (err: any) {
        failedTokenRef.current = activeToken;
        toast.error(err?.message || 'Không thể tải Soundboard');
      } finally {
        setLoadingSounds(false);
      }
    },
    [activeToken, toast]
  );

  useEffect(() => {
    if (activeToken) {
      loadGuilds();
      loadSounds();
    }
  }, [activeToken, loadGuilds, loadSounds]);

  useEffect(() => {
    if (guildId) {
      loadChannels(guildId);
      loadSounds(guildId);
    }
  }, [guildId, loadChannels, loadSounds]);

  const handleJoinVoice = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    if (!guildId.trim() || !channelId.trim()) {
      toast.warning('Vui lòng chọn hoặc nhập Server ID và Voice Channel ID');
      return;
    }
    setActionLoading(true);
    try {
      const st = await questApi.startVoiceAFK({
        token: activeToken,
        guildId: guildId.trim(),
        channelId: channelId.trim(),
        selfMute,
        selfDeaf,
        autoReconnect,
      });
      setStatus(st);
      toast.success('Đã bắt đầu treo Voice AFK');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể tham gia phòng thoại');
    } finally {
      setActionLoading(false);
    }
  };

  const handleLeaveVoice = async () => {
    setActionLoading(true);
    try {
      const st = await questApi.stopVoiceAFK();
      setStatus(st);
      toast.info('Đã rời phòng thoại');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể rời phòng thoại');
    } finally {
      setActionLoading(false);
    }
  };

  const handlePlaySound = async (s: SoundboardSound) => {
    const targetChannel = status?.inVoice ? status.channelId : channelId.trim();
    if (!activeToken || !targetChannel) {
      toast.warning('Hãy vào phòng thoại hoặc chọn Channel ID trước khi phát âm thanh');
      return;
    }
    setPlayingSoundId(s.soundId);
    try {
      await questApi.playSoundboardSound({
        token: activeToken,
        channelId: targetChannel,
        soundId: s.soundId,
        sourceGuildId: s.guildId || undefined,
      });
      toast.success(`Đã phát: ${s.emojiName || ''} ${s.name}`);
    } catch (err: any) {
      toast.error(err?.message || 'Không thể phát âm thanh Soundboard');
    } finally {
      setPlayingSoundId(null);
    }
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title="Voice AFK & Soundboard"
        description="Treo phòng thoại 24/7 tự động kết nối lại khi bị ngắt và phát âm thanh Soundboard trực tiếp."
        meta={
          <span className="inline-flex items-center gap-1.5 text-xs font-mono text-slate-300">
            <StatusDot tone={status?.inVoice ? 'ok' : status?.running ? 'warn' : 'idle'} />
            {status?.inVoice
              ? `Đang treo Voice (${formatDuration(status.uptimeSeconds)})`
              : status?.running
              ? 'Đang kết nối...'
              : 'Chưa vào phòng thoại'}
          </span>
        }
        actions={
          <button
            type="button"
            onClick={() => {
              loadGuilds();
              loadSounds(guildId);
            }}
            className="btn-secondary btn-sm"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loadingGuilds ? 'animate-spin' : ''}`} />
            <span>Tải lại Server</span>
          </button>
        }
      />

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        {/* Voice AFK Controls */}
        <form onSubmit={handleJoinVoice} className="lg:col-span-5 surface p-5 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-white flex items-center gap-2">
              <Headphones className="w-4 h-4 text-indigo-400" />
              <span>Cấu hình Treo Voice AFK</span>
            </h2>
            {status?.reconnectCount ? (
              <span className="text-xs font-mono text-emerald-400">
                Reconnect: {status.reconnectCount}
              </span>
            ) : null}
          </div>

          <div className="space-y-3">
            <div>
              <label htmlFor="voice-guild" className="field-label text-xs">
                Chọn Server (hoặc nhập Server ID)
              </label>
              {guilds.length > 0 ? (
                <select
                  id="voice-guild"
                  value={guildId}
                  onChange={(e) => setGuildId(e.target.value)}
                  className="input text-xs"
                >
                  <option value="">-- Chọn Server --</option>
                  {guilds.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name} ({g.id})
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  id="voice-guild"
                  type="text"
                  value={guildId}
                  onChange={(e) => setGuildId(e.target.value)}
                  placeholder="Nhập Server ID..."
                  className="input font-mono text-xs"
                />
              )}
            </div>

            <div>
              <label htmlFor="voice-channel" className="field-label text-xs flex items-center justify-between">
                <span>Kênh thoại (Voice Channel)</span>
                {loadingChannels && <Loader2 className="w-3 h-3 animate-spin text-indigo-400" />}
              </label>
              {channels.length > 0 ? (
                <select
                  id="voice-channel"
                  value={channelId}
                  onChange={(e) => setChannelId(e.target.value)}
                  className="input text-xs"
                >
                  {channels.map((ch) => (
                    <option key={ch.id} value={ch.id}>
                      {ch.name} ({ch.id})
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  id="voice-channel"
                  type="text"
                  value={channelId}
                  onChange={(e) => setChannelId(e.target.value)}
                  placeholder="Nhập Voice Channel ID..."
                  className="input font-mono text-xs"
                />
              )}
            </div>

            <div className="p-3 rounded-lg bg-canvas border border-line space-y-2.5 text-xs">
              <div className="flex items-center justify-between">
                <span className="text-slate-300 flex items-center gap-2">
                  <MicOff className="w-3.5 h-3.5 text-slate-400" />
                  Tắt Mic (Self Mute)
                </span>
                <Switch checked={selfMute} onChange={() => setSelfMute((v) => !v)} label="Self Mute" />
              </div>
              <div className="flex items-center justify-between">
                <span className="text-slate-300 flex items-center gap-2">
                  <VolumeX className="w-3.5 h-3.5 text-slate-400" />
                  Tắt Loa (Self Deaf)
                </span>
                <Switch checked={selfDeaf} onChange={() => setSelfDeaf((v) => !v)} label="Self Deaf" />
              </div>
              <div className="flex items-center justify-between">
                <span className="text-slate-300 flex items-center gap-2">
                  <RotateCcw className="w-3.5 h-3.5 text-emerald-400" />
                  Tự kết nối lại khi bị ngắt
                </span>
                <Switch
                  checked={autoReconnect}
                  onChange={() => setAutoReconnect((v) => !v)}
                  label="Auto Reconnect"
                />
              </div>
            </div>
          </div>

          <div className="flex items-center gap-2 pt-1">
            {status?.running ? (
              <button
                type="button"
                onClick={handleLeaveVoice}
                disabled={actionLoading}
                className="btn-danger flex-1 justify-center"
              >
                <PhoneOff className="w-4 h-4" />
                <span>Rời phòng thoại</span>
              </button>
            ) : (
              <button
                type="submit"
                disabled={actionLoading || !guildId.trim() || !channelId.trim()}
                className="btn-primary flex-1 justify-center"
              >
                {actionLoading ? (
                  <Loader2 className="w-4 h-4 animate-spin" />
                ) : (
                  <Headphones className="w-4 h-4" />
                )}
                <span>Vào treo Voice</span>
              </button>
            )}
          </div>
        </form>

        {/* Soundboard Panel */}
        <div className="lg:col-span-7 surface p-5 space-y-4">
          <div className="flex items-center justify-between">
            <div>
              <h2 className="text-sm font-semibold text-white flex items-center gap-2">
                <Volume2 className="w-4 h-4 text-emerald-400" />
                <span>Soundboard / Audio</span>
              </h2>
              <p className="text-xs text-slate-400 mt-0.5">
                Bấm vào âm thanh bất kỳ để phát trực tiếp vào phòng thoại đang treo.
              </p>
            </div>
            <button
              type="button"
              onClick={() => loadSounds(guildId)}
              disabled={loadingSounds}
              className="btn-secondary btn-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingSounds ? 'animate-spin' : ''}`} />
              <span>Tải âm thanh</span>
            </button>
          </div>

          {sounds.length === 0 ? (
            <div className="py-10 text-center text-xs text-slate-400 border border-dashed border-line rounded-lg">
              {loadingSounds ? 'Đang tải danh sách Soundboard...' : 'Chưa tải được âm thanh Soundboard.'}
            </div>
          ) : (
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-2.5 max-h-[340px] overflow-y-auto pr-1">
              {sounds.map((s) => (
                <button
                  key={`${s.guildId || 'def'}-${s.soundId}`}
                  type="button"
                  disabled={!s.available || playingSoundId === s.soundId}
                  onClick={() => handlePlaySound(s)}
                  className="p-3 rounded-lg bg-canvas hover:bg-raised border border-line text-left transition-colors flex items-center justify-between gap-2 disabled:opacity-45 cursor-pointer"
                >
                  <div className="min-w-0">
                    <p className="text-xs font-medium text-white truncate">
                      {s.emojiName ? `${s.emojiName} ` : ''}
                      {s.name}
                    </p>
                    <p className="text-[10px] font-mono text-slate-500">
                      {s.isDefault ? 'Mặc định' : 'Server'}
                    </p>
                  </div>
                  {playingSoundId === s.soundId ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin text-indigo-400 shrink-0" />
                  ) : (
                    <Volume2 className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                  )}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
