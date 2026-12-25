import React, { memo, useEffect, useState } from 'react';
import {
  ChevronDown,
  Copy,
  Cpu,
  Crosshair,
  Gift,
  Headphones,
  LayoutDashboard,
  LogIn,
  LogOut,
  Menu,
  Music,
  Power,
  ShieldOff,
  Sparkles,
  Terminal,
  Trash2,
  Tv,
  UserMinus,
  Users,
  Volume2,
  X,
  Zap,
} from 'lucide-react';
import { AuthUser, NavTabId } from '../types';
import { questApi } from '../services/api';
import { StatusDot } from './ui';
import { BRAND_NAME, BRAND_SUBTITLE } from '../constants/brand';
import { useToast } from './Toast';

interface SidebarProps {
  activeTab: NavTabId;
  onSelectTab: (tab: NavTabId) => void;
  user?: AuthUser | null;
  hasQuestToken: boolean;
  hasStreamTokens: boolean;
  questConnected: boolean;
  streamConnected: boolean;
  runningQuestsCount: number;
  streamPlaying: boolean;
  onOpenLoginModal: () => void;
}

interface NavGroup {
  id: string;
  title: string;
  collapsible?: boolean;
  items: Array<{
    id: NavTabId;
    label: string;
    icon: React.ComponentType<{ className?: string }>;
    badge?: React.ReactNode;
  }>;
}

const SidebarComponent: React.FC<SidebarProps> = ({
  activeTab,
  onSelectTab,
  user,
  questConnected,
  streamConnected,
  runningQuestsCount,
  streamPlaying,
  onOpenLoginModal,
}) => {
  const { toast } = useToast();
  const [mobileOpen, setMobileOpen] = useState(false);
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({
    cleanup: true,
    tools: true,
  });

  const handleShutdown = async () => {
    toast.info('Đang tắt Hachiiro Tool...');
    await questApi.shutdownApp();
  };

  const navGroups: NavGroup[] = [
    {
      id: 'core',
      title: 'Tự động hóa',
      items: [
        { id: 'home', label: 'Tổng quan', icon: LayoutDashboard },
        {
          id: 'quests',
          label: 'Discord Quests',
          icon: Sparkles,
          badge:
            runningQuestsCount > 0 ? (
              <span className="px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 border border-emerald-500/35 text-[10px] font-mono font-semibold tabular-nums">
                {runningQuestsCount}
              </span>
            ) : undefined,
        },
        {
          id: 'stream',
          label: 'Treo Stream',
          icon: Tv,
          badge: streamPlaying ? <StatusDot tone="ok" pulse /> : undefined,
        },
        { id: 'badges', label: 'Cày Giờ Chơi', icon: Cpu },
        { id: 'voice', label: 'Voice AFK', icon: Headphones },
        { id: 'voice_audio', label: 'Voice Audio', icon: Volume2 },
      ],
    },
    {
      id: 'cleanup',
      title: 'Dọn dẹp & Server',
      collapsible: true,
      items: [
        { id: 'deleter', label: 'Message Purger', icon: Trash2 },
        { id: 'server_cloner', label: 'Server Cloner', icon: Copy },
        { id: 'leave_servers', label: 'Rời Server & Reset', icon: LogOut },
        { id: 'remove_friends', label: 'Xóa Bạn Bè', icon: UserMinus },
        { id: 'unblock_users', label: 'Bỏ Block User', icon: ShieldOff },
      ],
    },
    {
      id: 'tools',
      title: 'Sniper, Hồ sơ & Hệ thống',
      collapsible: true,
      items: [
        { id: 'nitro_sniper', label: 'Nitro & Decor Sniper', icon: Gift },
        { id: 'username_sniper', label: 'Username Sniper', icon: Crosshair },
        { id: 'lyric', label: 'Status Lyric', icon: Music },
        { id: 'accounts', label: 'Cày Multi & Tài khoản', icon: Users },
        { id: 'logs', label: 'Gateway & Nhật ký', icon: Terminal },
      ],
    },
  ];

  // Auto-expand group containing the active tab if it was collapsed.
  useEffect(() => {
    for (const g of navGroups) {
      if (g.collapsible && g.items.some((it) => it.id === activeTab)) {
        setCollapsedGroups((prev) => (prev[g.id] ? { ...prev, [g.id]: false } : prev));
      }
    }
  }, [activeTab]);

  const toggleGroup = (id: string) => {
    setCollapsedGroups((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const handleSelect = (id: NavTabId) => {
    onSelectTab(id);
    setMobileOpen(false);
  };

  const sidebarContent = (
    <div className="flex flex-col h-full justify-between p-3 gap-3 select-none">
      {/* Brand Header */}
      <div className="space-y-3 min-h-0 flex-1 flex flex-col">
        <div className="px-2 pt-1 pb-3 border-b border-line flex items-center justify-between shrink-0">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-emerald-500/15 border border-emerald-500/40 text-emerald-400 grid place-items-center shrink-0">
              <Zap className="w-4 h-4" />
            </div>
            <div>
              <span className="text-[13px] font-bold text-white block leading-tight tracking-tight font-mono">
                {BRAND_NAME}
              </span>
              <span className="text-[10px] font-mono text-emerald-400/80 uppercase tracking-wider">{BRAND_SUBTITLE}</span>
            </div>
          </div>
          <button
            type="button"
            onClick={() => setMobileOpen(false)}
            className="lg:hidden btn-ghost btn-sm px-1.5"
            aria-label="Đóng menu"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Navigation Groups */}
        <nav aria-label="Menu chính" className="space-y-3.5 overflow-y-auto pr-0.5 flex-1">
          {navGroups.map((group) => {
            const collapsed = Boolean(group.collapsible && collapsedGroups[group.id]);
            return (
              <div key={group.id} className="space-y-1">
                {group.collapsible ? (
                  <button
                    type="button"
                    onClick={() => toggleGroup(group.id)}
                    aria-expanded={!collapsed}
                    className="w-full flex items-center justify-between px-2 py-1 text-[10px] font-mono uppercase tracking-wider text-slate-500 hover:text-slate-300 transition-colors cursor-pointer"
                  >
                    <span>{group.title}</span>
                    <ChevronDown
                      className={`w-3 h-3 transition-transform duration-150 ${
                        collapsed ? '-rotate-90' : ''
                      }`}
                    />
                  </button>
                ) : (
                  <p className="px-2 py-0.5 text-[10px] font-mono uppercase tracking-wider text-slate-500">
                    {group.title}
                  </p>
                )}

                {!collapsed && (
                  <div className="space-y-0.5">
                    {group.items.map((item) => {
                      const Icon = item.icon;
                      const active = activeTab === item.id;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          onClick={() => handleSelect(item.id)}
                          aria-current={active ? 'page' : undefined}
                          className={`group relative w-full flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-md text-left transition-colors duration-120 cursor-pointer ${
                            active
                              ? 'bg-emerald-500/12 text-white font-semibold border border-emerald-500/35'
                              : 'text-slate-400 hover:bg-overlay/70 hover:text-slate-100 border border-transparent'
                          }`}
                        >
                          {active && (
                            <span
                              aria-hidden
                              className="absolute left-0 top-1.5 bottom-1.5 w-[2.5px] rounded-r bg-emerald-400"
                            />
                          )}
                          <div className="flex items-center gap-2.5 min-w-0">
                            <Icon
                              className={`w-4 h-4 shrink-0 transition-colors ${
                                active ? 'text-emerald-400' : 'text-slate-400 group-hover:text-slate-200'
                              }`}
                            />
                            <span className="text-[13px] truncate">{item.label}</span>
                          </div>
                          {item.badge}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            );
          })}
        </nav>
      </div>

      {/* Engine Status & Account Footer */}
      <div className="pt-3 border-t border-line space-y-2.5 shrink-0">
        <div className="flex items-center justify-between px-1.5 text-[11px] font-mono text-slate-400">
          <span className="inline-flex items-center gap-1.5">
            <StatusDot tone={questConnected ? 'ok' : 'error'} />
            Quest
          </span>
          <span className="inline-flex items-center gap-1.5">
            <StatusDot tone={streamConnected ? 'ok' : 'warn'} />
            Stream
          </span>
        </div>

        <div className="flex items-center gap-1.5">
          <button
            type="button"
            onClick={onOpenLoginModal}
            className="flex-1 min-w-0 flex items-center gap-2.5 p-2 rounded-lg bg-raised hover:bg-overlay border border-line hover:border-line-strong transition-colors text-left cursor-pointer"
          >
            {user?.avatarUrl ? (
              <img
                src={user.avatarUrl}
                alt={user.username}
                className="w-7 h-7 rounded-full object-cover shrink-0 border border-line-strong"
              />
            ) : (
              <div className="w-7 h-7 rounded-full bg-[#5865F2]/20 border border-[#5865F2]/35 text-[#9ba5ff] font-bold text-xs grid place-items-center shrink-0">
                {user ? (user.username[0] || 'U').toUpperCase() : <LogIn className="w-3.5 h-3.5" />}
              </div>
            )}
            <div className="min-w-0">
              <div className="text-xs font-semibold text-white truncate max-w-[105px]">
                {user ? `@${user.username}` : 'Đăng nhập Discord'}
              </div>
              <div className="text-[10px] font-mono text-slate-400 truncate">
                {user ? 'Đổi tài khoản' : 'Chưa kết nối'}
              </div>
            </div>
          </button>

          <button
            type="button"
            onClick={handleShutdown}
            title="Tắt ứng dụng Hachiiro Tool"
            aria-label="Tắt ứng dụng"
            className="p-2.5 rounded-lg bg-raised hover:bg-[#F23F43]/15 border border-line hover:border-[#F23F43]/40 text-slate-400 hover:text-[#fda4af] transition-colors shrink-0 cursor-pointer"
          >
            <Power className="w-4 h-4" />
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <>
      {/* Mobile Bar */}
      <div className="lg:hidden sticky top-0 z-40 h-12 px-4 bg-[#070A0F]/95 backdrop-blur-md border-b border-line flex items-center justify-between">
        <div className="flex items-center gap-2">
          <div className="w-7 h-7 rounded-lg bg-emerald-500/15 border border-emerald-500/40 text-emerald-400 grid place-items-center shrink-0">
            <Zap className="w-3.5 h-3.5" />
          </div>
          <span className="text-sm font-bold font-mono text-white">{BRAND_NAME}</span>
        </div>
        <button type="button" onClick={() => setMobileOpen(true)} className="btn-secondary btn-sm">
          <Menu className="w-4 h-4" />
          <span>Menu</span>
        </button>
      </div>

      {/* Mobile Drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden flex">
          <div className="fixed inset-0 bg-black/75" onClick={() => setMobileOpen(false)} />
          <aside className="relative w-64 max-w-[85vw] bg-[#080B10] border-r border-line h-full overflow-y-auto">
            {sidebarContent}
          </aside>
        </div>
      )}

      {/* Fixed Desktop Sidebar */}
      <aside className="hidden lg:block w-[238px] shrink-0 bg-[#080B10] border-r border-line h-full overflow-hidden">
        {sidebarContent}
      </aside>
    </>
  );
};

export const Sidebar = memo(SidebarComponent);
export default Sidebar;
