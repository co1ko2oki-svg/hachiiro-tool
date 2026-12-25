import React, { useEffect, useMemo, useState } from 'react';
import { Gamepad2, Video } from 'lucide-react';
import { QuestDTO } from '../types';

interface QuestThumbnailProps {
  quest: QuestDTO;
  size?: 'sm' | 'md' | 'lg';
  className?: string;
}

const sizeClasses = {
  sm: 'w-8 h-8 rounded-lg',
  md: 'w-11 h-11 rounded-xl',
  lg: 'w-14 h-14 rounded-2xl',
};

const iconSizes = {
  sm: 'w-4 h-4',
  md: 'w-5 h-5',
  lg: 'w-7 h-7',
};

export const QuestThumbnail: React.FC<QuestThumbnailProps> = ({
  quest,
  size = 'md',
  className = '',
}) => {
  const isVideo = quest.task.type.includes('VIDEO');

  // Build ordered list of candidate URLs
  const candidateUrls = useMemo(() => {
    const list: string[] = [];
    const add = (url?: string | null) => {
      if (url && typeof url === 'string') {
        const trimmed = url.trim();
        if (trimmed && !list.includes(trimmed)) {
          list.push(trimmed);
        }
      }
    };

    add(quest.application?.iconUrl);
    add(quest.assets?.gameTile);
    add(quest.assets?.hero);
    add(quest.assets?.banner);
    add(quest.rewards?.assetUrl);

    if (quest.id) {
      add(`https://cdn.discordapp.com/quest-assets/${quest.id}/${quest.id}.png`);
      add(`https://cdn.discordapp.com/assets/quests/${quest.id}/dark/hero.png`);
    }
    if (quest.application?.id) {
      add(`https://cdn.discordapp.com/app-icons/${quest.application.id}/icon.png?size=256`);
    }

    return list;
  }, [
    quest.id,
    quest.application?.id,
    quest.application?.iconUrl,
    quest.assets?.gameTile,
    quest.assets?.hero,
    quest.assets?.banner,
    quest.rewards?.assetUrl,
  ]);

  const [candidateIndex, setCandidateIndex] = useState(0);
  const [hasLoaded, setHasLoaded] = useState(false);

  useEffect(() => {
    setCandidateIndex(0);
    setHasLoaded(false);
  }, [quest.id, candidateUrls]);

  const currentUrl = candidateUrls[candidateIndex];
  const allCandidatesFailed = candidateIndex >= candidateUrls.length;

  const handleImageError = () => {
    setCandidateIndex((prev) => prev + 1);
    setHasLoaded(false);
  };

  const handleImageLoad = () => {
    setHasLoaded(true);
  };

  const containerSizeClass = sizeClasses[size];
  const iconSizeClass = iconSizes[size];

  // If no candidate exists or all failed, render a clean, high-contrast SVG badge
  if (allCandidatesFailed || !currentUrl) {
    return (
      <div
        className={`${containerSizeClass} flex items-center justify-center shrink-0 bg-raised border border-line relative overflow-hidden select-none ${className}`}
        title={quest.name}
        aria-hidden="true"
      >
        {isVideo ? (
          <Video className={`${iconSizeClass} text-slate-300`} />
        ) : (
          <Gamepad2 className={`${iconSizeClass} text-slate-300`} />
        )}
      </div>
    );
  }

  return (
    <div
      className={`${containerSizeClass} relative overflow-hidden shrink-0 bg-canvas border border-line select-none ${className}`}
    >
      {!hasLoaded && (
        <div className="absolute inset-0 bg-raised flex items-center justify-center text-slate-400">
          {isVideo ? (
            <Video className="w-3.5 h-3.5 opacity-40" />
          ) : (
            <Gamepad2 className="w-3.5 h-3.5 opacity-40" />
          )}
        </div>
      )}

      <img
        key={currentUrl}
        src={currentUrl}
        alt={quest.name || 'Quest thumbnail'}
        loading="lazy"
        decoding="async"
        onLoad={handleImageLoad}
        onError={handleImageError}
        className={`w-full h-full object-cover transition-opacity duration-300 ease-out ${
          hasLoaded ? 'opacity-100' : 'opacity-0'
        }`}
      />
    </div>
  );
};

export const QuestBanner: React.FC<{ quest: QuestDTO }> = ({ quest }) => {
  const isVideo = quest.task.type.includes('VIDEO');

  const candidates = useMemo(() => {
    const list: string[] = [];
    const pushUnique = (u: string) => {
      if (u && !list.includes(u)) list.push(u);
    };
    const add = (url?: string | null) => {
      if (!url || typeof url !== 'string') return;
      const trimmed = url.trim();
      if (!trimmed) return;
      pushUnique(trimmed);

      const bases = [trimmed];
      if (trimmed.includes('/quest-assets/')) {
        bases.push(trimmed.replace('/quest-assets/', '/quests/'));
      } else if (trimmed.includes('/quests/')) {
        bases.push(trimmed.replace('/quests/', '/quest-assets/'));
      }

      for (const b of bases) {
        pushUnique(b);
        if (b.endsWith('.png')) {
          pushUnique(b.slice(0, -4) + '.jpg');
          pushUnique(b.slice(0, -4) + '.webp');
        }
      }
    };

    add(quest.assets?.hero);
    add(quest.assets?.banner);
    add(quest.assets?.gameTile);
    add(quest.application?.iconUrl);
    add(quest.rewards?.assetUrl);
    return list;
  }, [
    quest.assets?.hero,
    quest.assets?.banner,
    quest.assets?.gameTile,
    quest.application?.iconUrl,
    quest.rewards?.assetUrl,
  ]);

  const [idx, setIdx] = useState(0);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    setIdx(0);
    setLoaded(false);
  }, [quest.id, candidates]);

  const src = candidates[idx];
  const failedAll = idx >= candidates.length || !src;

  if (failedAll) {
    return (
      <div className="w-full h-full flex flex-col items-center justify-center gap-2 bg-gradient-to-br from-[#13161C] via-[#0D0F13] to-[#08090C] text-slate-400">
        {isVideo ? <Video className="w-8 h-8 opacity-40" /> : <Gamepad2 className="w-8 h-8 opacity-40" />}
        <span className="text-xs font-medium text-slate-400 px-4 truncate max-w-full">
          {quest.application?.name || quest.name}
        </span>
      </div>
    );
  }

  return (
    <>
      {!loaded && (
        <div className="absolute inset-0 bg-gradient-to-br from-[#13161C] to-[#090A0D] flex items-center justify-center">
          {isVideo ? <Video className="w-7 h-7 text-slate-600" /> : <Gamepad2 className="w-7 h-7 text-slate-600" />}
        </div>
      )}
      <img
        key={src}
        src={src}
        alt=""
        aria-hidden="true"
        loading="lazy"
        decoding="async"
        onLoad={() => setLoaded(true)}
        onError={() => {
          setLoaded(false);
          setIdx((prev) => prev + 1);
        }}
        className={`w-full h-full object-cover transition-opacity duration-300 ${
          loaded ? 'opacity-100' : 'opacity-0'
        }`}
      />
    </>
  );
};
