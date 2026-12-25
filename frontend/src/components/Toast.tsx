import React, { createContext, useContext, useState, useCallback, useMemo, useRef, useEffect } from 'react';
import { CheckCircle2, AlertCircle, AlertTriangle, Info, X } from 'lucide-react';

export type ToastType = 'success' | 'error' | 'warning' | 'info';

export interface ToastItem {
  id: string;
  type: ToastType;
  message: string;
  title?: string;
  duration?: number;
}

interface ToastMethods {
  showToast: (type: ToastType, message: string, title?: string, duration?: number) => void;
  success: (message: string, title?: string) => void;
  error: (message: string, title?: string) => void;
  warning: (message: string, title?: string) => void;
  info: (message: string, title?: string) => void;
}

interface ToastContextValue extends ToastMethods {
  toast: ToastMethods;
}

const ToastContext = createContext<ToastContextValue | null>(null);

const TOAST_META: Record<
  ToastType,
  { icon: React.ComponentType<{ className?: string }>; accent: string; iconColor: string }
> = {
  success: { icon: CheckCircle2, accent: 'border-l-[#23A55A]', iconColor: 'text-[#4ade80]' },
  error: { icon: AlertCircle, accent: 'border-l-[#F23F43]', iconColor: 'text-[#fda4af]' },
  warning: { icon: AlertTriangle, accent: 'border-l-[#F0B232]', iconColor: 'text-[#fbbf24]' },
  info: { icon: Info, accent: 'border-l-[#00A8FC]', iconColor: 'text-[#38bdf8]' },
};

export const ToastProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const timersRef = useRef<Map<string, ReturnType<typeof setTimeout>>>(new Map());

  const removeToast = useCallback((id: string) => {
    const timer = timersRef.current.get(id);
    if (timer) {
      clearTimeout(timer);
      timersRef.current.delete(id);
    }
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  useEffect(() => {
    const timers = timersRef.current;
    return () => {
      timers.forEach((t) => clearTimeout(t));
      timers.clear();
    };
  }, []);

  const showToast = useCallback(
    (type: ToastType, message: string, title?: string, duration = 3800) => {
      const normalized = message.trim();
      if (!normalized) return;

      let duplicate = false;
      setToasts((prev) => {
        if (prev.some((t) => t.type === type && t.message === normalized)) {
          duplicate = true;
          return prev;
        }
        const id = `${Date.now()}_${Math.random().toString(36).substring(2, 7)}`;
        const newToast: ToastItem = { id, type, message: normalized, title, duration };
        if (duration > 0) {
          const timer = setTimeout(() => {
            removeToast(id);
          }, duration);
          timersRef.current.set(id, timer);
        }
        return [...prev.slice(-2), newToast];
      });
      void duplicate;
    },
    [removeToast]
  );

  const success = useCallback(
    (message: string, title?: string) => showToast('success', message, title),
    [showToast]
  );
  const error = useCallback(
    (message: string, title?: string) => showToast('error', message, title, 4500),
    [showToast]
  );
  const warning = useCallback(
    (message: string, title?: string) => showToast('warning', message, title),
    [showToast]
  );
  const info = useCallback(
    (message: string, title?: string) => showToast('info', message, title),
    [showToast]
  );

  const contextValue = useMemo<ToastContextValue>(() => {
    const methods: ToastMethods = { showToast, success, error, warning, info };
    return { ...methods, toast: methods };
  }, [showToast, success, error, warning, info]);

  return (
    <ToastContext.Provider value={contextValue}>
      {children}
      <div
        className="fixed bottom-4 right-4 left-4 sm:left-auto z-[60] flex flex-col gap-2 sm:w-[360px] pointer-events-none"
        aria-live="polite"
      >
        {toasts.map((t) => {
          const cfg = TOAST_META[t.type];
          const Icon = cfg.icon;

          return (
            <div
              key={t.id}
              className={`pointer-events-auto toast-in flex items-start gap-3 px-3.5 py-3 rounded-lg bg-overlay border border-line-strong border-l-[3px] ${cfg.accent} shadow-xl`}
              role={t.type === 'error' ? 'alert' : 'status'}
            >
              <Icon className={`w-4 h-4 shrink-0 mt-0.5 ${cfg.iconColor}`} />
              <div className="flex-1 min-w-0 text-[13px] leading-5">
                {t.title && <p className="font-semibold text-white">{t.title}</p>}
                <p className="text-slate-200 break-words">{t.message}</p>
              </div>
              <button
                type="button"
                onClick={() => removeToast(t.id)}
                className="text-slate-400 hover:text-white p-0.5 -mr-1 rounded transition-colors shrink-0 cursor-pointer"
                aria-label="Đóng thông báo"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
          );
        })}
      </div>
    </ToastContext.Provider>
  );
};

export const useToast = () => {
  const context = useContext(ToastContext);
  if (!context) {
    throw new Error('useToast must be used within a ToastProvider');
  }
  return context;
};
