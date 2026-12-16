import { BookOpen, FolderGit2, MessagesSquare, type LucideIcon } from 'lucide-react'

export interface ProjectLink {
  label: string
  href: string
  icon: LucideIcon
}

/** Where the project lives outside the app. Each opens in a new tab. */
export const PROJECT_LINKS: readonly ProjectLink[] = [
  { label: 'Documentation', href: 'https://forum.hhf.technology/c/docs/middleware-manager-docs/111', icon: BookOpen },
  { label: 'Source on GitHub', href: 'https://github.com/hhftechnology/middleware-manager', icon: FolderGit2 },
  { label: 'Community forum', href: 'https://forum.hhf.technology', icon: MessagesSquare },
]

/** The product's name as the brand writes it. */
export const PRODUCT_NAME = 'middleware-manager'
