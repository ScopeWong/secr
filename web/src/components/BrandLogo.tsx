import React from 'react'

/**
 * Secr 中书省 Q 版品牌 Logo（古建筑版，无人物形象）
 *
 * 设计语义：
 *   1) Q 版古代官署小殿（朱柱、金匾、双层飞檐、紫色宝顶印玺） → "中书省"古代官署
 *   2) 屋脊向左右两侧弧形发射的金色光带（带光粒）              → "任务下发"
 *   3) 殿前两侧底部各一颗发光节点（紫粉渐变 + 白色高光）        → "节点管理"
 *
 * 与 `web/public/favicon.svg` 同一份视觉，用于菜单栏左侧 / 登录卡片内联展示。
 * 通过 props.size 控制渲染尺寸；颜色采用与登录页同色域（#6c8aff / #b88bff / #ff8fc7）。
 *
 * 注：每个实例使用独立的 gradient id 后缀（idSeed），避免同一页面多次挂载时
 * SVG `<defs>` id 冲突导致渐变错乱。
 */
export interface BrandLogoProps {
  /** 渲染像素尺寸，默认 28 */
  size?: number
  /** 自定义 className（用于外层动效，如 hover 旋转） */
  className?: string
  /** 自定义 style */
  style?: React.CSSProperties
  /** 唯一 id 种子；同页多个实例需传不同值，默认 "brand" */
  idSeed?: string
}

const BrandLogo: React.FC<BrandLogoProps> = ({
  size = 28,
  className,
  style,
  idSeed = 'brand'
}) => {
  // 拼出与本实例绑定的 gradient id，避免冲突
  const ids = {
    bg: `${idSeed}-bg`,
    roof: `${idSeed}-roof`,
    wall: `${idSeed}-wall`,
    plaque: `${idSeed}-plaque`,
    node: `${idSeed}-node`,
    beam: `${idSeed}-beam`,
    beam2: `${idSeed}-beam2`
  }

  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 64 64"
      width={size}
      height={size}
      role="img"
      aria-label="Secr 中书省"
      className={className}
      style={style}
    >
      <defs>
        <linearGradient id={ids.bg} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#c8d6ff" />
          <stop offset="50%" stopColor="#e3d2ff" />
          <stop offset="100%" stopColor="#ffd0ee" />
        </linearGradient>
        <linearGradient id={ids.roof} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#5a73e8" />
          <stop offset="100%" stopColor="#8aa0ff" />
        </linearGradient>
        <linearGradient id={ids.wall} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#e76b6b" />
          <stop offset="100%" stopColor="#c9434f" />
        </linearGradient>
        <linearGradient id={ids.plaque} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#fff0b8" />
          <stop offset="100%" stopColor="#f0a85a" />
        </linearGradient>
        <radialGradient id={ids.node} cx="50%" cy="50%" r="50%">
          <stop offset="0%" stopColor="#ffb1de" />
          <stop offset="100%" stopColor="#9466e6" />
        </radialGradient>
        <linearGradient id={ids.beam} x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="#f0a85a" stopOpacity="0" />
          <stop offset="50%" stopColor="#ffd76a" stopOpacity="1" />
          <stop offset="100%" stopColor="#ff8fc7" stopOpacity="0.9" />
        </linearGradient>
        <linearGradient id={ids.beam2} x1="1" y1="0" x2="0" y2="0">
          <stop offset="0%" stopColor="#ff8fc7" stopOpacity="0.9" />
          <stop offset="50%" stopColor="#ffd76a" stopOpacity="1" />
          <stop offset="100%" stopColor="#f0a85a" stopOpacity="0" />
        </linearGradient>
      </defs>

      {/* 背景圆 */}
      <circle cx="32" cy="32" r="30" fill={`url(#${ids.bg})`} />

      {/* 任务下发：屋脊向两侧节点发射的金色光带（先画，置于殿身后） */}
      <g fill="none" strokeLinecap="round">
        <path
          d="M 32 14 Q 18 14 9 50"
          stroke={`url(#${ids.beam})`}
          strokeWidth="2.2"
          opacity="0.85"
        />
        <path
          d="M 32 14 Q 46 14 55 50"
          stroke={`url(#${ids.beam2})`}
          strokeWidth="2.2"
          opacity="0.85"
        />
        <circle cx="16" cy="22" r="0.9" fill="#fff3b8" />
        <circle cx="48" cy="22" r="0.9" fill="#fff3b8" />
        <circle cx="12" cy="36" r="0.7" fill="#ffd76a" />
        <circle cx="52" cy="36" r="0.7" fill="#ffd76a" />
      </g>

      {/* 上层屋顶（歇山顶，夸张大屋檐 + 翘角） */}
      <path
        d="M 14 24 Q 32 10 50 24 L 54 27 Q 52 22 32 14 Q 12 22 10 27 Z"
        fill={`url(#${ids.roof})`}
        stroke="#3b4fa8"
        strokeWidth="0.6"
        strokeLinejoin="round"
      />
      <path
        d="M 18 22 Q 32 14 46 22"
        stroke="#ffffff"
        strokeWidth="1"
        opacity="0.45"
        fill="none"
        strokeLinecap="round"
      />
      <line
        x1="16"
        y1="25"
        x2="48"
        y2="25"
        stroke="#2f3f8a"
        strokeWidth="0.6"
        opacity="0.55"
      />
      {/* 正中宝顶：紫色印玺，呼应"中书省"印信 */}
      <circle cx="32" cy="14.5" r="2.4" fill="#9466e6" stroke="#5a3aa8" strokeWidth="0.5" />
      <circle cx="32" cy="14.5" r="0.9" fill="#fff3b8" />

      {/* 下层屋檐 */}
      <path
        d="M 11 32 Q 32 24 53 32 L 56 35 Q 53 32 32 28 Q 11 32 8 35 Z"
        fill={`url(#${ids.roof})`}
        stroke="#3b4fa8"
        strokeWidth="0.6"
        strokeLinejoin="round"
      />
      <line
        x1="13"
        y1="33"
        x2="51"
        y2="33"
        stroke="#2f3f8a"
        strokeWidth="0.5"
        opacity="0.5"
      />

      {/* 殿身：朱红墙体 + 两根红柱 + 朱门 + 金匾 */}
      <rect x="11" y="48" width="42" height="4" rx="1" fill="#a8a8c2" />
      <rect x="9" y="50" width="46" height="3" rx="1" fill="#c8c8da" />
      <rect x="14" y="35" width="36" height="14" fill={`url(#${ids.wall})`} />
      <rect x="15" y="35" width="2.4" height="14" fill="#a83434" />
      <rect x="46.6" y="35" width="2.4" height="14" fill="#a83434" />
      {/* 朱门 */}
      <path d="M 28 49 L 28 42 Q 32 39 36 42 L 36 49 Z" fill="#7a2530" />
      <line
        x1="32"
        y1="40.5"
        x2="32"
        y2="49"
        stroke="#3a1218"
        strokeWidth="0.5"
        opacity="0.7"
      />
      <circle cx="30" cy="45.5" r="0.5" fill="#f0a85a" />
      <circle cx="34" cy="45.5" r="0.5" fill="#f0a85a" />
      {/* 中央金匾（竖三道象征诏书文字） */}
      <rect
        x="24"
        y="35.5"
        width="16"
        height="5"
        rx="0.8"
        fill={`url(#${ids.plaque})`}
        stroke="#a86a1a"
        strokeWidth="0.5"
      />
      <line x1="28" y1="36.6" x2="28" y2="39.4" stroke="#a86a1a" strokeWidth="0.6" />
      <line x1="32" y1="36.6" x2="32" y2="39.4" stroke="#a86a1a" strokeWidth="0.6" />
      <line x1="36" y1="36.6" x2="36" y2="39.4" stroke="#a86a1a" strokeWidth="0.6" />

      {/* 节点管理：殿前左右两颗发光节点 */}
      <g>
        <circle
          cx="9"
          cy="50"
          r="3.6"
          fill={`url(#${ids.node})`}
          stroke="#7a4ad8"
          strokeWidth="0.5"
        />
        <circle cx="8.2" cy="49.2" r="1.1" fill="#ffffff" opacity="0.9" />
        <circle
          cx="55"
          cy="50"
          r="3.6"
          fill={`url(#${ids.node})`}
          stroke="#7a4ad8"
          strokeWidth="0.5"
        />
        <circle cx="54.2" cy="49.2" r="1.1" fill="#ffffff" opacity="0.9" />
      </g>
    </svg>
  )
}

export default BrandLogo
