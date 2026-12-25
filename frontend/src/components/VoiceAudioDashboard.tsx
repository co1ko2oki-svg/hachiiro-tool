import React, { useCallback, useEffect, useState } from 'react';
import { FolderOpen, Loader2, Music, Play, RefreshCw, Square } from 'lucide-react';
import { questApi } from '../services/api';
import {
  AuthUser,
  VoiceAudioStatus,
  VoiceChannelItem,
  VoiceGuildItem,
} from '../types';
import { useToast } from './Toast';
import { PageHeader, StatusDot, Switch } from './ui';

interface VoiceAudioDashboardProps {
  user: AuthUser | null;
  token: string;
}

export const VoiceAudioDashboard: React.FC<VoiceAudioDashboardProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [guilds, setGuilds] = useState<VoiceGuildItem[]>([]);
  const [channels, setChannels] = useState<VoiceChannelItem[]>([]);
  const [localFiles, setLocalFiles] = useState<string[]>([]);

  const [guildId, setGuildId] = useState('');
  const [channelId, setChannelId] = useState('');
  const [source, setSource] = useState('');
  const [loop, setLoop] = useState(false);

  const [status, setStatus] = useState<VoiceAudioStatus | null>(null);
  const [loading, setLoading] = useState(false);

  const loadData = useCallback(async () => {
    questApi.listAudioFiles().then((r) => setLocalFiles(r.files || []));
    if (!activeToken) return;
    try {
      const res = await questApi.getVoiceGuilds(activeToken);
      setGuilds(res.guilds || []);
    } catch {}
  }, [activeToken]);

  const pollStatus = useCallback(async () => {
    try {
      const st = await questApi.getVoiceAudioStatus();
      setStatus(st);
    } catch {}
  }, []);

  useEffect(() => {
    loadData();
    pollStatus();
    const timer = setInterval(pollStatus, 1000);
    return () => clearInterval(timer);
  }, [loadData, pollStatus]);

  useEffect(() => {
    if (!activeToken || !guildId) {
      setChannels([]);
      return;
    }
    questApi
      .getVoiceChannels(activeToken, guildId)
      .then((res) => {
        setChannels(res.channels || []);
        if (res.channels?.length > 0) {
          setChannelId((prev) =>
            res.channels.some((c) => c.id === prev) ? prev : res.channels[0].id
          );
        }
      })
      .catch(() => {});
  }, [activeToken, guildId]);

  const handlePlay = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    if (!guildId.trim() || !channelId.trim() || !source.trim()) {
      toast.warning('Vui lòng chọn Server, Voice Channel và nhập nguồn âm thanh');
      return;
    }
    setLoading(true);
    try {
      const st = await questApi.playVoiceAudio({
        token: activeToken,
        guildId: guildId.trim(),
        channelId: channelId.trim(),
        source: source.trim(),
        loop,
      });
      setStatus(st);
      toast.success('Đã bắt đầu phát âm thanh vào Voice Channel');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể phát âm thanh');
    } finally {
      setLoading(false);
    }
  };

  const handleStop = async () => {
    setLoading(true);
    try {
      const st = await questApi.stopVoiceAudio();
      setStatus(st);
      toast.info('Đã dừng phát âm thanh');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="space-y-6 max-w-5xl mx-auto">
      <PageHeader
        title="Voice Audio Player (Golang Opus)"
        description="Phát nhạc MP3, WAV, OGG hoặc link YouTube trực tiếp vào phòng thoại Discord bằng gói tin Opus RTP viết hoàn toàn bằng Go."
        actions={
          <button type="button" onClick={loadData} className="btn-secondary btn-sm">
            <RefreshCw className="w-3.5 h-3.5" />
            <span>Tải lại Server &amp; File</span>
          </button>
        }
      />

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <form onSubmit={handlePlay} className="lg:col-span-7 surface p-5 space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label htmlFor="va-guild" className="field-label text-xs">
                Chọn Server
              </label>
              {guilds.length > 0 ? (
                <select
                  id="va-guild"
                  value={guildId}
                  onChange={(e) => setGuildId(e.target.value)}
                  className="input text-xs"
                >
                  <option value="">-- Chọn Server --</option>
                  {guilds.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  id="va-guild"
                  type="text"
                  value={guildId}
                  onChange={(e) => setGuildId(e.target.value)}
                  placeholder="Server ID..."
                  className="input font-mono text-xs"
                />
              )}
            </div>

            <div>
              <label htmlFor="va-channel" className="field-label text-xs">
                Kênh thoại (Voice Channel)
              </label>
              {channels.length > 0 ? (
                <select
                  id="va-channel"
                  value={channelId}
                  onChange={(e) => setChannelId(e.target.value)}
                  className="input text-xs"
                >
                  {channels.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
                </select>
              ) : (
                <input
                  id="va-channel"
                  type="text"
                  value={channelId}
                  onChange={(e) => setChannelId(e.target.value)}
                  placeholder="Channel ID..."
                  className="input font-mono text-xs"
                />
              )}
            </div>
          </div>

          <div>
            <label htmlFor="va-source" className="field-label text-xs flex items-center gap-1.5">
              <Music className="w-3.5 h-3.5 text-slate-300" />
              <span>Link YouTube / URL âm thanh / Đường dẫn file</span>
            </label>
            <input
              id="va-source"
              type="text"
              value={source}
              onChange={(e) => setSource(e.target.value)}
              placeholder="https://youtube.com/watch?v=... hoặc audio/nhac.mp3"
              className="input text-xs"
            />
          </div>

          <div className="flex items-center justify-between p-3 rounded-lg bg-canvas border border-line text-xs">
            <span className="text-slate-300">Lặp lại liên tục (Loop)</span>
            <Switch checked={loop} onChange={() => setLoop((v) => !v)} label="Loop Audio" />
          </div>

          {status && status.status !== 'idle' && (
            <div className="p-3.5 rounded-lg bg-canvas border border-line space-y-1 text-xs">
              <div className="flex items-center justify-between">
                <span className="inline-flex items-center gap-1.5 font-medium text-white">
                  <StatusDot
                    tone={
                      status.playing ? 'ok' : status.status === 'error' ? 'error' : 'idle'
                    }
                  />
                  {status.message || status.status}
                </span>
                <span className="font-mono text-slate-400">
                  {status.elapsedSec}s · {status.framesSent} frames
                </span>
              </div>
              {status.lastError && <p className="text-rose-300">{status.lastError}</p>}
            </div>
          )}

          <div className="flex items-center gap-2">
            {status?.playing ? (
              <button
                type="button"
                onClick={handleStop}
                disabled={loading}
                className="btn-danger flex-1 justify-center"
              >
                <Square className="w-3.5 h-3.5 fill-current" />
                <span>Dừng phát Audio</span>
              </button>
            ) : (
              <button
                type="submit"
                disabled={loading || !guildId.trim() || !channelId.trim() || !source.trim()}
                className="btn-primary flex-1 justify-center"
              >
                {loading ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-3.5 h-3.5 fill-current" />}
                <span>Phát vào Voice Channel</span>
              </button>
            )}
          </div>
        </form>

        <div className="lg:col-span-5 surface p-5 space-y-3">
          <h2 className="text-sm font-semibold text-white flex items-center gap-2">
            <FolderOpen className="w-4 h-4 text-slate-300" />
            <span>File cục bộ (audio/ &amp; videos/)</span>
          </h2>
          {localFiles.length === 0 ? (
            <p className="text-xs text-slate-400 py-8 text-center">
              Chưa có file trong thư mục audio/ hoặc videos/. Bạn vẫn có thể dán link YouTube hoặc đường dẫn file bất kỳ ở bên trái.
            </p>
          ) : (
            <div className="space-y-1.5 max-h-[300px] overflow-y-auto">
              {localFiles.map((f) => (
                <button
                  key={f}
                  type="button"
                  onClick={() => setSource(f)}
                  className="w-full p-2.5 rounded-lg bg-canvas hover:bg-overlay border border-line text-left text-xs text-slate-200 truncate cursor-pointer"
                >
                  {f}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
