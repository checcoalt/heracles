import { siDocker, siGithub } from 'simple-icons';
import { brandIcon } from './brand';

/*
 * The logos the app itself shows, imported one by one so only their paths reach the main bundle.
 * A logo names a product: use it where the product is meant (GitHub, Docker), never as a generic
 * symbol. The full set is in the icon catalog, for the IconPicker.
 */

export const GitHubLogo = brandIcon(siGithub);
export const DockerLogo = brandIcon(siDocker);
