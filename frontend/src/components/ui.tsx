import React, { useEffect, useId } from 'react';
import { Check, X } from 'lucide-react';

export type Tone = 'ok' | 'warn' | 'error' | 'idle' | 'brand';

const toneDot: Record<Tone, string> = {
  ok: 'bg-[#10B981]',
  warn: 'bg-[#F59E0B]',
  error: 'bg-[#F43F5E]',
  idle: 'bg-slate-400',
  brand: 'bg-[#22D3EE]',
};

const toneBar: Record<Tone, string> = {
  ok: 'bg-[#10B981]',
  warn: 'bg-[#F59E0B]',
  error: 'bg-[#F43F5E]',
  idle: 'bg-slate-400',
  brand: 'bg-gradient-to-r from-[#10B981] to-[#22D3EE]',
};

const toneBadge: Record<Tone, string> = {
  ok: 'bg-[#10B981]/12 text-[#34D399] border-[#10B981]/35',
  warn: 'bg-[#F59E0B]/12 text-[#FBBF24] border-[#F59E0B]/35',
  error: 'bg-[#F43F5E]/12 text-[#FDA4AF] border-[#F43F5E]/35',
  idle: 'bg-white/[0.04] text-slate-300 border-line-strong',
  brand: 'bg-[#22D3EE]/12 text-[#67E8F9] border-[#22D3EE]/35',
};

export const StatusDot: React.FC<{ tone: Tone; pulse?: boolean; className?: string }> = ({
  tone,
  pulse = false,
  className = '',
}) => (
  <span
    aria-hidden
    className={`inline-block w-2 h-2 rounded-full shrink-0 ${toneDot[tone]} ${
      pulse ? 'animate-pulse' : ''
    } ${className}`}
  />
);

export const StatusBadge: React.FC<{
  tone?: Tone;
  children: React.ReactNode;
  dot?: boolean;
  className?: string;
}> = ({ tone = 'idle', children, dot = false, className = '' }) => (
  <span
    className={`inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-md border text-[11px] font-mono font-medium ${toneBadge[tone]} ${className}`}
  >
    {dot && <StatusDot tone={tone} />}
    <span>{children}</span>
  </span>
);

export const ProgressBar: React.FC<{ value: number; tone?: Tone; label?: string }> = ({
  value,
  tone = 'brand',
  label,
}) => {
  const clamped = Math.min(100, Math.max(0, value));
  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(clamped)}
      aria-label={label}
      className="h-2 w-full bg-[#1C212E] rounded-full overflow-hidden"
    >
      <div
        className={`h-full w-full origin-left rounded-full transition-transform duration-300 ease-out ${toneBar[tone]}`}
        style={{ transform: `scaleX(${clamped / 100})` }}
      />
    </div>
  );
};

interface PageHeaderProps {
  title: string;
  description?: React.ReactNode;
  meta?: React.ReactNode;
  actions?: React.ReactNode;
}

export const PageHeader: React.FC<PageHeaderProps> = ({ title, description, meta, actions }) => (
  <header className="flex flex-col gap-3 md:flex-row md:items-end md:justify-between pb-4 border-b border-line">
    <div className="min-w-0 space-y-1">
      <div className="flex items-center gap-2">
        <span className="font-mono text-xs text-emerald-400 select-none">&gt;_</span>
        <h1 className="text-xl sm:text-[21px] font-bold tracking-tight text-white">{title}</h1>
      </div>
      {description && <p className="text-[13px] text-slate-400 max-w-[64ch] leading-relaxed">{description}</p>}
      {meta && <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 pt-1 text-xs text-slate-300">{meta}</div>}
    </div>
    {actions && <div className="flex flex-wrap items-center gap-2 shrink-0">{actions}</div>}
  </header>
);

interface SectionProps {
  id?: string;
  title: string;
  description?: React.ReactNode;
  action?: React.ReactNode;
  children: React.ReactNode;
  className?: string;
}

export const Section: React.FC<SectionProps> = ({ id, title, description, action, children, className = '' }) => (
  <section id={id} className={className}>
    <div className="flex items-baseline justify-between gap-4 mb-3">
      <div className="min-w-0">
        <h2 className="text-[15px] font-semibold text-white">{title}</h2>
        {description && <p className="mt-0.5 text-xs text-slate-400 max-w-[58ch]">{description}</p>}
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
    {children}
  </section>
);

interface SwitchProps {
  checked: boolean;
  onChange: () => void;
  disabled?: boolean;
  label: string;
}

export const Switch: React.FC<SwitchProps> = ({ checked, onChange, disabled, label }) => (
  <button
    type="button"
    role="switch"
    aria-checked={checked}
    aria-label={label}
    disabled={disabled}
    onClick={onChange}
    className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors duration-150 cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed ${
      checked ? 'bg-[#5865F2]' : 'bg-[#262E3F]'
    }`}
  >
    <span
      className={`inline-block h-4 w-4 rounded-full bg-white shadow transition-transform duration-150 ${
        checked ? 'translate-x-[18px]' : 'translate-x-0.5'
      }`}
    />
  </button>
);

interface CheckboxProps {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  disabled?: boolean;
}

export const Checkbox: React.FC<CheckboxProps> = ({ checked, onChange, label, disabled }) => (
  <button
    type="button"
    role="checkbox"
    aria-checked={checked}
    disabled={disabled}
    onClick={() => onChange(!checked)}
    className="inline-flex items-center gap-2 text-xs text-slate-200 hover:text-white disabled:opacity-45 cursor-pointer select-none"
  >
    <span
      className={`w-4 h-4 rounded border flex items-center justify-center transition-colors ${
        checked
          ? 'bg-[#5865F2] border-[#5865F2] text-white'
          : 'bg-[#0D1017] border-[#2C3446] hover:border-[#404B64]'
      }`}
    >
      {checked && <Check className="w-3 h-3 stroke-[3]" />}
    </span>
    <span>{label}</span>
  </button>
);

interface SliderProps {
  value: number;
  min: number;
  max: number;
  step?: number;
  onChange: (val: number) => void;
  label?: string;
  unit?: string;
}

export const Slider: React.FC<SliderProps> = ({
  value,
  min,
  max,
  step = 1,
  onChange,
  label,
  unit = '',
}) => (
  <div className="space-y-1.5">
    {label && (
      <div className="flex items-center justify-between text-xs">
        <span className="text-slate-300 font-medium">{label}</span>
        <span className="font-mono text-[#9ba5ff] tabular-nums">
          {value}
          {unit}
        </span>
      </div>
    )}
    <input
      type="range"
      min={min}
      max={max}
      step={step}
      value={value}
      onChange={(e) => onChange(Number(e.target.value))}
      className="w-full h-1.5 rounded-full appearance-none bg-[#1F2533] accent-[#5865F2] cursor-pointer"
    />
  </div>
);

interface SegmentedOption<T extends string> {
  value: T;
  label: string;
  count?: number;
}

interface SegmentedControlProps<T extends string> {
  options: ReadonlyArray<SegmentedOption<T>>;
  value: T;
  onChange: (value: T) => void;
  ariaLabel: string;
}

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
  ariaLabel,
}: SegmentedControlProps<T>) {
  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className="inline-flex items-center gap-1 p-1 rounded-lg bg-[#0D1017] border border-line overflow-x-auto max-w-full"
    >
      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(opt.value)}
            className={`h-7 px-3 rounded-md text-xs font-medium whitespace-nowrap transition-colors cursor-pointer ${
              active
                ? 'bg-[#5865F2] text-white shadow-sm'
                : 'text-slate-400 hover:text-white hover:bg-white/[0.05]'
            }`}
          >
            {opt.label}
            {opt.count !== undefined && (
              <span
                className={`ml-1.5 tabular-nums font-mono text-[11px] ${
                  active ? 'text-white/90' : 'text-slate-500'
                }`}
              >
                {opt.count}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}

interface EmptyStateProps {
  title: string;
  description?: React.ReactNode;
  action?: React.ReactNode;
  icon?: React.ReactNode;
}

export const EmptyState: React.FC<EmptyStateProps> = ({ title, description, action, icon }) => (
  <div className="py-12 px-6 text-center flex flex-col items-center">
    {icon && (
      <div className="mb-3 w-10 h-10 rounded-xl bg-overlay border border-line flex items-center justify-center text-slate-400">
        {icon}
      </div>
    )}
    <p className="text-sm font-semibold text-white text-center">{title}</p>
    {description && (
      <p className="mt-1 text-xs text-slate-400 max-w-sm text-center leading-relaxed">{description}</p>
    )}
    {action && <div className="mt-4 flex justify-center">{action}</div>}
  </div>
);

interface DialogProps {
  isOpen: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  children: React.ReactNode;
  footer?: React.ReactNode;
  size?: 'sm' | 'md' | 'lg';
}

export const Dialog: React.FC<DialogProps> = ({
  isOpen,
  onClose,
  title,
  description,
  children,
  footer,
  size = 'md',
}) => {
  const titleId = useId();

  useEffect(() => {
    if (!isOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKey);
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [isOpen, onClose]);

  if (!isOpen) return null;

  const sizeClass =
    size === 'sm' ? 'sm:max-w-sm' : size === 'lg' ? 'sm:max-w-lg' : 'sm:max-w-md';

  return (
    <div className="fixed inset-0 z-50 flex items-end sm:items-center justify-center p-0 sm:p-4">
      <div className="absolute inset-0 bg-black/75 backdrop-blur-[2px]" onClick={onClose} aria-hidden />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className={`relative w-full ${sizeClass} bg-overlay border border-line-strong rounded-t-xl sm:rounded-xl shadow-2xl modal-in`}
      >
        <div className="flex items-start justify-between gap-4 px-5 pt-5 pb-3 border-b border-line">
          <div>
            <h2 id={titleId} className="text-[15px] font-semibold text-white">
              {title}
            </h2>
            {description && (
              <p className="mt-1 text-xs text-slate-400 leading-relaxed">{description}</p>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="btn-ghost btn-sm -mr-1.5 -mt-1 px-1.5"
            aria-label="Đóng"
          >
            <X className="w-4 h-4" />
          </button>
        </div>
        <div className="px-5 py-4 max-h-[75vh] overflow-y-auto">{children}</div>
        {footer && (
          <div className="flex items-center justify-end gap-2 px-5 py-3.5 border-t border-line bg-raised/60 rounded-b-xl">
            {footer}
          </div>
        )}
      </div>
    </div>
  );
};
