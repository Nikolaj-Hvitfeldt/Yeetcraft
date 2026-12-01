import { Link } from 'react-router-dom'
import logoDaytimeFull from '../../assets/logos/logoDaytimeFull.webp'
import logoMidnightFull from '../../assets/logos/logoMidnightFull.webp'
import { useTheme, useWriteAccess } from '../../hooks'
import { cn } from '../../utils/cn'
import { REVIEW_PATH } from '../../utils/routes'
import { ThemeSwitcher } from '../ThemeSwitcher'

const logosByTheme = {
  daytime: logoDaytimeFull,
  midnight: logoMidnightFull,
} as const

export function HomeNavigation({ homePath }: HomeNavigationProps) {
  const { theme } = useTheme()
  const canWrite = useWriteAccess()

  return (
    // Editors get a Review link; let their header wrap on phones so the theme
    // switcher stays on screen. The visitor layout is unchanged.
    <nav
      className={cn(
        'flex w-full items-center justify-between px-xs py-sm',
        canWrite && 'flex-wrap gap-y-sm',
      )}
    >
      <Link
        to={homePath}
        className="flex items-center gap-md rounded-md border border-transparent py-sm pr-md outline-none transition-colors focus:border-accent-primary focus-visible:border-accent-primary"
      >
        <span className="flex size-14 shrink-0 items-center justify-center overflow-hidden rounded-md shadow-lg">
          <img
            src={logosByTheme[theme]}
            alt=""
            width={56}
            height={56}
            className="size-full object-contain"
          />
        </span>
        <div>
          <p className="font-heading text-xl font-bold leading-6 text-accent-primary">YeetCraft</p>
          <p className="text-on-image text-xs font-semibold leading-4 text-text-accent">
            Mythic+ Hall of Shame
          </p>
        </div>
      </Link>
      <div className="flex items-center gap-sm">
        {canWrite ? (
          <Link
            to={REVIEW_PATH}
            className="inline-flex h-9 items-center rounded-[20px] border border-border-subtle bg-surface-base px-md text-xs font-semibold text-text-secondary outline-none transition-colors hover:border-accent-primary hover:text-accent-primary focus-visible:border-accent-primary"
          >
            Review
          </Link>
        ) : null}
        <ThemeSwitcher />
      </div>
    </nav>
  )
}

interface HomeNavigationProps {
  homePath: string
}
