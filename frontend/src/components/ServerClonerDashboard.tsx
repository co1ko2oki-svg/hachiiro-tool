import React, { useCallback, useEffect, useState } from 'react';
import { Copy, Loader2, Play, RefreshCw, Square } from 'lucide-react';
import { questApi } from '../services/api';
import { AccountGuildItem, AuthUser, ServerCloneStatus } from '../types';
import { useToast } from './Toast';
import { PageHeader, ProgressBar, StatusDot, Switch } from './ui';

interface ServerClonerDashboardProps {
  user: AuthUser | null;
  token: string;
}

export const ServerClonerDashboard: React.FC<ServerClonerDashboardProps> = ({ user, token }) => {
  const { toast } = useToast();
  const activeToken = token || user?.tokens?.questToken || '';

  const [guilds, setGuilds] = useState<AccountGuildItem[]>([]);
  const [sourceId, setSourceId] = useState('');
  const [destId, setDestId] = useState('');
  const [newName, setNewName] = useState('');
  const [cloneRoles, setCloneRoles] = useState(true);
  const [cloneChannels, setCloneChannels] = useState(true);
  const [cloneEmojis, setCloneEmojis] = useState(false);
  const [clearDest, setClearDest] = useState(false);

  const [status, setStatus] = useState<ServerCloneStatus | null>(null);
  const [starting, setStarting] = useState(false);
  const [loadingGuilds, setLoadingGuilds] = useState(false);

  const loadGuilds = useCallback(async () => {
    if (!activeToken) return;
    setLoadingGuilds(true);
    try {
      const res = await questApi.listAccountGuilds(activeToken);
      setGuilds(res.guilds || []);
    } catch {
      // Ignore transient errors
    } finally {
      setLoadingGuilds(false);
    }
  }, [activeToken]);

  const pollStatus = useCallback(async () => {
    try {
      const st = await questApi.getClonerStatus();
      setStatus(st);
    } catch {}
  }, []);

  useEffect(() => {
    loadGuilds();
    pollStatus();
    const timer = setInterval(pollStatus, 1200);
    return () => clearInterval(timer);
  }, [loadGuilds, pollStatus]);

  const handleStart = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!activeToken) {
      toast.warning('Vui lòng đăng nhập tài khoản trước');
      return;
    }
    if (!sourceId.trim()) {
      toast.warning('Vui lòng chọn hoặc nhập Server Nguồn (Source ID)');
      return;
    }
    setStarting(true);
    try {
      const st = await questApi.startCloner({
        token: activeToken,
        sourceId: sourceId.trim(),
        destId: destId.trim(),
        newName: newName.trim(),
        cloneRoles,
        cloneChannels,
        cloneEmojis,
        clearDest,
      });
      setStatus(st);
      toast.success('Đã bắt đầu sao chép cấu trúc Server');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể bắt đầu Server Cloner');
    } finally {
      setStarting(false);
    }
  };

  const handleStop = async () => {
    try {
      const st = await questApi.stopCloner();
      setStatus(st);
      toast.info('Đã dừng Server Cloner');
    } catch (err: any) {
      toast.error(err?.message || 'Không thể dừng');
    }
  };

  const pct = status && status.total > 0 ? Math.min(100, (status.done / status.total) * 100) : 0;

  return (
    <div className="space-y-6 max-w-4xl mx-auto">
      <PageHeader
        title="Server Cloner"
        description="Sao chép toàn bộ Roles, Categories, Channels (kèm phân quyền) và Emojis từ một Server sang Server mới hoặc có sẵn."
        actions={
          <button
            type="button"
            onClick={loadGuilds}
            disabled={loadingGuilds}
            className="btn-secondary btn-sm"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loadingGuilds ? 'animate-spin' : ''}`} />
            <span>Tải lại Server</span>
          </button>
        }
      />

      <form onSubmit={handleStart} className="surface p-5 space-y-4">
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div>
            <label htmlFor="cloner-source" className="field-label text-xs">
              Server Nguồn (Source Server)
            </label>
            {guilds.length > 0 ? (
              <select
                id="cloner-source"
                value={sourceId}
                onChange={(e) => setSourceId(e.target.value)}
                className="input text-xs"
              >
                <option value="">-- Chọn Server nguồn --</option>
                {guilds.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name} ({g.id})
                  </option>
                ))}
              </select>
            ) : (
              <input
                id="cloner-source"
                type="text"
                value={sourceId}
                onChange={(e) => setSourceId(e.target.value)}
                placeholder="Nhập Source Server ID..."
                className="input font-mono text-xs"
              />
            )}
          </div>

          <div>
            <label htmlFor="cloner-dest" className="field-label text-xs">
              Server Đích (để trống = Tự tạo Server mới)
            </label>
            <input
              id="cloner-dest"
              type="text"
              value={destId}
              onChange={(e) => setDestId(e.target.value)}
              placeholder="Nhập Destination Server ID hoặc để trống..."
              className="input font-mono text-xs"
            />
          </div>
        </div>

        {!destId.trim() && (
          <div>
            <label htmlFor="cloner-newname" className="field-label text-xs">
              Tên Server mới (tùy chọn)
            </label>
            <input
              id="cloner-newname"
              type="text"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="Mặc định: <Tên Server Nguồn> (Clone)"
              className="input text-xs"
            />
          </div>
        )}

        <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 p-3.5 rounded-lg bg-canvas border border-line text-xs">
          <div className="flex items-center justify-between gap-2">
            <span className="text-slate-300">Clone Roles</span>
            <Switch checked={cloneRoles} onChange={() => setCloneRoles((v) => !v)} label="Clone Roles" />
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="text-slate-300">Clone Channels</span>
            <Switch
              checked={cloneChannels}
              onChange={() => setCloneChannels((v) => !v)}
              label="Clone Channels"
            />
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="text-slate-300">Clone Emojis</span>
            <Switch
              checked={cloneEmojis}
              onChange={() => setCloneEmojis((v) => !v)}
              label="Clone Emojis"
            />
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="text-slate-300">Xóa đích cũ</span>
            <Switch checked={clearDest} onChange={() => setClearDest((v) => !v)} label="Xóa đích cũ" />
          </div>
        </div>

        {status && status.status !== 'idle' && (
          <div className="p-3.5 rounded-lg bg-canvas border border-line space-y-2">
            <div className="flex items-center justify-between text-xs">
              <span className="inline-flex items-center gap-1.5 font-medium text-white">
                <StatusDot
                  tone={
                    status.running ? 'brand' : status.status === 'completed' ? 'ok' : 'error'
                  }
                />
                {status.step}: {status.message}
              </span>
              <span className="font-mono text-slate-400">
                {status.done}/{status.total}
              </span>
            </div>
            <ProgressBar value={pct} tone={status.status === 'completed' ? 'ok' : 'brand'} />
            {status.lastError && <p className="text-xs text-rose-300">{status.lastError}</p>}
          </div>
        )}

        <div className="flex items-center gap-2">
          {status?.running ? (
            <button type="button" onClick={handleStop} className="btn-danger flex-1 justify-center">
              <Square className="w-3.5 h-3.5 fill-current" />
              <span>Dừng Clone</span>
            </button>
          ) : (
            <button
              type="submit"
              disabled={starting || !sourceId.trim()}
              className="btn-primary flex-1 justify-center"
            >
              {starting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Copy className="w-4 h-4" />}
              <span>Bắt đầu Clone Server</span>
            </button>
          )}
        </div>
      </form>
    </div>
  );
};
