import PocketBase, { RecordModel } from "pocketbase";
import {
  Trail,
  User,
  MVTTrail,
  TrailRating,
  TrailComment,
  TrailCommentWithUser,
  RatingStats,
  RatingAverage,
} from "../types";
import { handleApiError } from "../utils/errorHandling";
import { API_BASE_URL } from "../utils/apiBaseUrl";

const pb = new PocketBase(API_BASE_URL);

pb.autoCancellation(false);

if (pb.authStore.isValid) {
  // Trigger a test API call to verify the token is still valid
  pb.collection("users")
    .authRefresh()
    .catch((error: { status?: number }) => {
      // Only the server ending the session signs out (the SDK itself clears
      // on a 401): with no network (status 0) the rider stays signed in, as
      // the offline maps need.
      if ([401, 403, 404].includes(error.status ?? 0)) {
        pb.authStore.clear();
      }
    });
}

export class PocketBaseService {
  static async loginWithGoogle(): Promise<User> {
    const authData = await pb
      .collection("users")
      .authWithOAuth2({ provider: "google" });
    return {
      id: authData.record.id,
      email: authData.record.email,
      name: authData.record.name,
      avatar: authData.record.avatar,
      role: authData.record.role,
    };
  }

  static logout(): void {
    pb.authStore.clear();
  }

  static getCurrentUser(): User | null {
    if (!pb.authStore.isValid || !pb.authStore.model) {
      return null;
    }

    return {
      id: pb.authStore.model.id,
      email: pb.authStore.model.email,
      name: pb.authStore.model.name,
      avatar: pb.authStore.model.avatar,
      role: pb.authStore.model.role,
    };
  }

  /** The signed-in user's token, for requests made outside the SDK. */
  static authToken(): string {
    return pb.authStore.token;
  }

  static isAuthenticated(): boolean {
    return pb.authStore.isValid;
  }

  static onAuthChange(callback: (user: User | null) => void): () => void {
    const unsubscribe = pb.authStore.onChange(() => {
      const currentUser = this.getCurrentUser();
      callback(currentUser);
    });

    return unsubscribe;
  }

  static async createTrail(formData: FormData): Promise<Trail> {
    if (!pb.authStore.isValid) {
      throw new Error("You must be logged in to create a trail");
    }

    try {
      const record = await pb.collection("trails").create(formData);
      return this.formatTrail(record);
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static async getTrail(id: string): Promise<Trail> {
    const record = await pb.collection("trails").getOne(id, {
      expand: "owner",
    });

    return this.formatTrail(record);
  }

  static async updateTrail(id: string, formData: FormData): Promise<Trail> {
    if (!pb.authStore.isValid) {
      throw new Error("You must be logged in to update a trail");
    }

    try {
      const record = await pb.collection("trails").update(id, formData, {
        expand: "owner",
      });
      return this.formatTrail(record);
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static async deleteTrail(id: string): Promise<void> {
    if (!pb.authStore.isValid) {
      throw new Error("You must be logged in to delete a trail");
    }

    try {
      await pb.collection("trails").delete(id);
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static getTrailFileUrl(trail: Trail): string {
    return `${pb.baseUrl}/api/files/trails/${trail.id}/${trail.file}`;
  }

  static async updateUser(id: string, data: { name?: string }): Promise<User> {
    if (!pb.authStore.isValid) {
      throw new Error("You must be logged in to update your profile");
    }
    const record = await pb.collection("_pb_users_auth_").update(id, data);
    pb.authStore.save(pb.authStore.token, record);
    return {
      id: record.id,
      email: record.email,
      name: record.name,
      avatar: record.avatar,
      role: record.role,
    };
  }

  static canEditTrail(trail: Trail | MVTTrail, user: User | null): boolean {
    if (!user) return false;
    if (user.role === "Admin") return true;
    // Unridden trails are proposals any editor may improve; viewers never edit.
    if (trail.ridden === false && user.role === "Editor") return true;
    if (trail.owner === user.id) return true;
    return false;
  }

  private static formatTrail(record: RecordModel): Trail {
    return {
      id: record.id,
      name: record.name,
      description: record.description,
      level: record.level,
      tags: record.tags || [],
      file: record.file,
      owner: record.expand?.owner || record.owner,
      created: record.created,
      updated: record.updated,
      ridden: record.ridden,
    };
  }

  // RATINGS METHODS

  static async getTrailRatingStats(
    trailId: string,
    userId?: string,
  ): Promise<RatingStats> {
    try {
      // Get rating average from the new collection for better performance
      const ratingAverageResponse = await pb
        .collection("rating_average")
        .getList(1, 1, {
          filter: `trail = "${trailId}"`,
        });

      let count = 0;
      let average = 0;

      if (ratingAverageResponse.items.length > 0) {
        const ratingAverage = ratingAverageResponse
          .items[0] as unknown as RatingAverage;
        count = ratingAverage.count;
        average = ratingAverage.average;
      }

      // Get user's specific rating if userId provided
      let userRating: number | undefined;
      if (userId) {
        try {
          const userRatingResponse = await pb
            .collection("trail_ratings")
            .getList(1, 1, {
              filter: `trail = "${trailId}" && user = "${userId}"`,
            });
          userRating =
            userRatingResponse.items.length > 0
              ? userRatingResponse.items[0].rating
              : undefined;
        } catch (error) {
          // User rating not found or error - continue without it
          console.warn("Could not fetch user rating:", error);
        }
      }

      return {
        count,
        average: Math.round(average * 100) / 100, // Round to 2 decimal places
        userRating,
      };
    } catch (error) {
      console.warn("Failed to load rating stats:", handleApiError(error).message);
      return { count: 0, average: 0 };
    }
  }

  static async upsertTrailRating(
    trailId: string,
    rating: number,
  ): Promise<TrailRating> {
    try {
      const user = pb.authStore.model;
      if (!user) throw new Error("User not authenticated");

      const existingRatings = await pb
        .collection("trail_ratings")
        .getList(1, 1, {
          filter: `trail = "${trailId}" && user = "${user.id}"`,
        });

      if (existingRatings.items.length > 0) {
          const updated = await pb
          .collection("trail_ratings")
          .update(existingRatings.items[0].id, {
            rating,
          });
        return updated as unknown as TrailRating;
      } else {
          const created = await pb.collection("trail_ratings").create({
          trail: trailId,
          user: user.id,
          rating,
        });
        return created as unknown as TrailRating;
      }
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static async deleteTrailRating(ratingId: string): Promise<void> {
    try {
      await pb.collection("trail_ratings").delete(ratingId);
    } catch (error) {
      throw handleApiError(error);
    }
  }

  // COMMENTS METHODS

  static async getTrailCommentCount(trailId: string): Promise<number> {
    try {
      const response = await pb.collection("trail_comments").getList(1, 1, {
        filter: `trail = "${trailId}"`,
      });
      return response.totalItems;
    } catch (error) {
      console.warn("Failed to load comment count:", handleApiError(error).message);
      return 0;
    }
  }

  static async getTrailComments(
    trailId: string,
  ): Promise<TrailCommentWithUser[]> {
    try {
      const response = await pb.collection("trail_comments").getList(1, 500, {
        filter: `trail = "${trailId}"`,
        expand: "user",
        sort: "-created",
      });
      return response.items as unknown as TrailCommentWithUser[];
    } catch (error) {
      console.warn("Failed to load comments:", handleApiError(error).message);
      return [];
    }
  }

  static async createTrailComment(
    trailId: string,
    comment: string,
  ): Promise<TrailComment> {
    try {
      const user = pb.authStore.model;
      if (!user) throw new Error("User not authenticated");

      const created = await pb.collection("trail_comments").create({
        trail: trailId,
        user: user.id,
        comment,
      });
      return created as unknown as TrailComment;
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static async updateTrailComment(
    commentId: string,
    comment: string,
  ): Promise<TrailComment> {
    try {
      const updated = await pb.collection("trail_comments").update(commentId, {
        comment,
      });
      return updated as unknown as TrailComment;
    } catch (error) {
      throw handleApiError(error);
    }
  }

  static async deleteTrailComment(commentId: string): Promise<void> {
    try {
      await pb.collection("trail_comments").delete(commentId);
    } catch (error) {
      throw handleApiError(error);
    }
  }
}

export default pb;
